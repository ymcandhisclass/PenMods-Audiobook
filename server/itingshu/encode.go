package itingshu

import (
	"encoding/base64"
	"strings"
)

// encodeURIComponent 复刻 JS 的 encodeURIComponent：不转义的字符集合是
// A-Z a-z 0-9 - _ . ! ~ * ' ( )，其余 UTF-8 字节一律 %XX 大写。
func encodeURIComponent(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	b.Grow(len(s) * 3)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if encodeURIComponentSafe(c) {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hex[c>>4])
		b.WriteByte(hex[c&0x0f])
	}
	return b.String()
}

func encodeURIComponentSafe(c byte) bool {
	switch {
	case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		return true
	}
	switch c {
	case '-', '_', '.', '!', '~', '*', '\'', '(', ')':
		return true
	}
	return false
}

// EncodePlayBody 构造 readplay 请求体：base64(encodeURIComponent(JSON))。
// JSON 的字段顺序固定为 novelid,chapterid,type,salt，与站点前端一致。
func EncodePlayBody(novelID, chapterID, salt string) string {
	jsonBody := `{"novelid":"` + jsonEscape(novelID) + `","chapterid":"` + jsonEscape(chapterID) +
		`","type":2,"salt":"` + jsonEscape(salt) + `"}`
	return base64.StdEncoding.EncodeToString([]byte(encodeURIComponent(jsonBody)))
}

// jsonEscape 只处理 JSON 字符串里必须转义的字符；_b/_p/_c 是字母数字串，
// 这里做完整处理以防站点改版。
func jsonEscape(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 8)
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		default:
			if r < 0x20 {
				const hex = "0123456789abcdef"
				b.WriteString(`\u00`)
				b.WriteByte(hex[byte(r)>>4])
				b.WriteByte(hex[byte(r)&0x0f])
				continue
			}
			b.WriteRune(r)
		}
	}
	return b.String()
}
