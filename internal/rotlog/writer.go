// Package rotlog 提供按日期与大小滚动的本地日志写入器。
package rotlog

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultMaxBytes = 10 << 20
	defaultKeep     = 7
)

// Writer 是并发安全的滚动日志写入器，实现 io.Writer 与 io.Closer。
type Writer struct {
	mu     sync.Mutex
	dir    string
	prefix string
	max    int64
	keep   int
	clock  func() time.Time

	file   *os.File
	day    string
	seq    int
	size   int64
	closed bool
}

// New 创建写入器并确保目录存在。
// maxBytes <= 0 时默认 10MiB，keep <= 0 时默认保留 7 个文件。
func New(dir, prefix string, maxBytes int64, keep int) (*Writer, error) {
	if maxBytes <= 0 {
		maxBytes = defaultMaxBytes
	}
	if keep <= 0 {
		keep = defaultKeep
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("创建日志目录失败: %w", err)
	}
	return &Writer{
		dir:    dir,
		prefix: prefix,
		max:    maxBytes,
		keep:   keep,
		clock:  time.Now,
	}, nil
}

// Write 写入日志；当天文件超过大小上限或日期变化时自动滚动。
func (w *Writer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return 0, os.ErrClosed
	}
	day := w.clock().Format("20060102")
	if w.file == nil || w.day != day {
		if err := w.openDayLocked(day); err != nil {
			return 0, err
		}
	}
	if w.size > 0 && w.size+int64(len(p)) > w.max {
		if err := w.openSeqLocked(day, w.seq+1); err != nil {
			return 0, err
		}
	}
	n, err := w.file.Write(p)
	w.size += int64(n)
	return n, err
}

// Close 关闭当前文件；可重复调用。
func (w *Writer) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil
	}
	w.closed = true
	if w.file != nil {
		err := w.file.Close()
		w.file = nil
		return err
	}
	return nil
}

// openDayLocked 打开指定日期已有的最新分片（不存在则创建基础文件）。
func (w *Writer) openDayLocked(day string) error {
	return w.openFileLocked(day, w.maxSeqLocked(day))
}

func (w *Writer) openSeqLocked(day string, seq int) error {
	return w.openFileLocked(day, seq)
}

func (w *Writer) openFileLocked(day string, seq int) error {
	path := w.pathFor(day, seq)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("打开日志文件失败: %w", err)
	}
	old := w.file
	w.file = f
	w.day = day
	w.seq = seq
	if info, statErr := f.Stat(); statErr == nil {
		w.size = info.Size()
	} else {
		w.size = 0
	}
	if old != nil {
		_ = old.Close()
	}
	w.pruneLocked(path)
	return nil
}

func (w *Writer) pathFor(day string, seq int) string {
	if seq <= 0 {
		return filepath.Join(w.dir, fmt.Sprintf("%s-%s.log", w.prefix, day))
	}
	return filepath.Join(w.dir, fmt.Sprintf("%s-%s-%d.log", w.prefix, day, seq))
}

// maxSeqLocked 返回某天已存在分片的最大序号（基础文件为 0）。
func (w *Writer) maxSeqLocked(day string) int {
	entries, err := os.ReadDir(w.dir)
	if err != nil {
		return 0
	}
	base := w.prefix + "-" + day
	maxSeq := 0
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasPrefix(name, base) {
			continue
		}
		rest := name[len(base):]
		if rest == ".log" {
			continue
		}
		if !strings.HasPrefix(rest, "-") || !strings.HasSuffix(rest, ".log") {
			continue
		}
		if n, err := strconv.Atoi(rest[1 : len(rest)-4]); err == nil && n > maxSeq {
			maxSeq = n
		}
	}
	return maxSeq
}

// parseName 从文件名解析日期与分片序号，用于保留排序时的同时间兜底。
func (w *Writer) parseName(name string) (string, int) {
	rest := strings.TrimPrefix(name, w.prefix+"-")
	rest = strings.TrimSuffix(rest, ".gz")
	rest = strings.TrimSuffix(rest, ".log")
	if len(rest) < 8 {
		return rest, 0
	}
	day := rest[:8]
	tail := rest[8:]
	if tail == "" {
		return day, 0
	}
	if strings.HasPrefix(tail, "-") {
		if n, err := strconv.Atoi(tail[1:]); err == nil {
			return day, n
		}
	}
	return rest, 0
}

// pruneLocked 删除超出保留数量的最旧日志文件。
func (w *Writer) pruneLocked(current string) {
	entries, err := os.ReadDir(w.dir)
	if err != nil {
		return
	}
	type logFile struct {
		name string
		mod  time.Time
		day  string
		seq  int
	}
	var files []logFile
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		matched, _ := filepath.Match(w.prefix+"-*.log*", name)
		if !matched {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		day, seq := w.parseName(name)
		files = append(files, logFile{name: name, mod: info.ModTime(), day: day, seq: seq})
	}
	if len(files) <= w.keep {
		return
	}
	sort.Slice(files, func(i, j int) bool {
		if files[i].mod.Equal(files[j].mod) {
			if files[i].day != files[j].day {
				return files[i].day < files[j].day
			}
			if files[i].seq != files[j].seq {
				return files[i].seq < files[j].seq
			}
			return files[i].name < files[j].name
		}
		return files[i].mod.Before(files[j].mod)
	})
	remove := len(files) - w.keep
	currentName := filepath.Base(current)
	for _, f := range files {
		if remove <= 0 {
			break
		}
		if f.name == currentName {
			continue
		}
		if err := os.Remove(filepath.Join(w.dir, f.name)); err == nil {
			remove--
		}
	}
}
