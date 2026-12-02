package rotlog

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func logFiles(t *testing.T, dir, prefix string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, prefix+"-*.log*"))
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestConcurrentWritesRecoverable(t *testing.T) {
	dir := t.TempDir()
	w, err := New(dir, "app", 2048, 1000)
	if err != nil {
		t.Fatal(err)
	}

	const goroutines = 16
	const perGoroutine = 100
	var wg sync.WaitGroup
	errs := make(chan error, goroutines*perGoroutine)
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < perGoroutine; i++ {
				line := fmt.Sprintf("g%02d-%03d\n", g, i)
				if _, err := w.Write([]byte(line)); err != nil {
					errs <- err
				}
			}
		}(g)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("并发写入失败: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	files := logFiles(t, dir, "app")
	if len(files) == 0 {
		t.Fatal("未生成日志文件")
	}
	var all strings.Builder
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		all.Write(b)
	}
	content := all.String()
	if got := strings.Count(content, "\n"); got != goroutines*perGoroutine {
		t.Fatalf("行数=%d, 期望 %d", got, goroutines*perGoroutine)
	}
	for g := 0; g < goroutines; g++ {
		for i := 0; i < perGoroutine; i++ {
			line := fmt.Sprintf("g%02d-%03d\n", g, i)
			if !strings.Contains(content, line) {
				t.Fatalf("缺少内容: %q", line)
			}
		}
	}
}

func TestRotationBySize(t *testing.T) {
	dir := t.TempDir()
	w, err := New(dir, "rot", 16, 100)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		if _, err := w.Write([]byte("0123456789\n")); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if files := logFiles(t, dir, "rot"); len(files) <= 1 {
		t.Fatalf("未发生滚动，文件数=%d", len(files))
	}
}

func TestRetentionDeletesOldest(t *testing.T) {
	dir := t.TempDir()
	w, err := New(dir, "keep", 12, 3)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		if _, err := w.Write([]byte(fmt.Sprintf("%02d\n", i))); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	files := logFiles(t, dir, "keep")
	if len(files) != 3 {
		t.Fatalf("保留文件数=%d, 期望 3", len(files))
	}
	var all strings.Builder
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		all.Write(b)
	}
	if !strings.Contains(all.String(), "19\n") {
		t.Fatalf("最新内容被误删: %q", all.String())
	}
}

func TestRotationByDate(t *testing.T) {
	dir := t.TempDir()
	w, err := New(dir, "day", 1<<20, 10)
	if err != nil {
		t.Fatal(err)
	}
	cur := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	w.clock = func() time.Time { return cur }
	if _, err := w.Write([]byte("first")); err != nil {
		t.Fatal(err)
	}
	cur = time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	if _, err := w.Write([]byte("second")); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"day-20260101.log", "day-20260102.log"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("缺少按日期文件 %s: %v", name, err)
		}
	}
}
