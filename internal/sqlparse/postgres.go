package sqlparse

import "bytes"

// pgParser 解析 PostgreSQL 前端消息。
// 启动包之后是「1 字节类型 + 4 字节长度 + 负载」，SQL 出现在 Query('Q') 与 Parse('P')。
//
// 注意：psql、pgjdbc/kingbase8jdbc 默认 sslmode=prefer、gssencmode=prefer，即使最终走明文，
// 也会先发 SSLRequest/GSSENCRequest。因此收到协商包不能直接停止，需要看后续字节：
// 0x16 表示客户端开始 TLS 握手（服务端同意加密，之后不可解析），否则是服务端拒绝后的明文启动包。
type pgParser struct {
	buf   []byte
	state int // 0 等待启动包/协商包，1 消息循环，2 已停止，3 等待协商结果
}

func (p *pgParser) feed(data []byte, max int, emit func(kind, sql string)) {
	if p.state == 2 {
		return
	}
	p.buf = append(p.buf, data...)
	for {
		switch p.state {
		case 0: // 启动包或加密协商包
			if len(p.buf) < 8 {
				return
			}
			n := be32(p.buf[:4])
			if n < 8 || n > 10000 {
				p.stop()
				return
			}
			if len(p.buf) < n {
				return
			}
			code := be32(p.buf[4:8])
			p.buf = p.buf[n:]
			switch code {
			case 80877102: // CancelRequest
				p.stop()
				return
			case 80877103, 80877104: // SSLRequest / GSSENCRequest
				p.state = 3
			default:
				p.state = 1
			}
		case 3: // 协商之后：判断是否真的进入了加密
			if len(p.buf) == 0 {
				return
			}
			if p.buf[0] == 0x16 { // TLS ClientHello：服务端同意了加密
				p.stop()
				return
			}
			p.state = 0 // 服务端拒绝协商，继续按明文处理
		case 1: // 消息循环
			if len(p.buf) < 5 {
				return
			}
			typ := p.buf[0]
			n := be32(p.buf[1:5])
			if n < 4 || n > 64<<20 {
				p.stop()
				return
			}
			total := 1 + n
			if len(p.buf) < total {
				return
			}
			payload := p.buf[5:total]
			p.buf = p.buf[total:]
			switch typ {
			case 'Q':
				emit("query", cleanSQL(payload, max))
			case 'P':
				// Parse: statement-name\0 SQL\0 param-types
				if i := bytes.IndexByte(payload, 0); i >= 0 {
					rest := payload[i+1:]
					if j := bytes.IndexByte(rest, 0); j >= 0 {
						emit("prepare", cleanSQL(rest[:j], max))
					}
				}
			}
		}
	}
}

func (p *pgParser) stop() {
	p.state = 2
	p.buf = nil
}
