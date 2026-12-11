package itingshu

import (
	"strconv"
	"strings"
)

// 极简 HTML 扫描器：不依赖第三方解析库（x/net/html 属于第三方），
// 只做两件事——按顺序列出标签（含属性）与抽取标签之间的纯文本。
// 站点是服务端渲染的固定模板，这已足够；属性解析允许任意顺序/引号/无等号空格。

type tag struct {
	name      string // 小写标签名
	attrs     map[string]string
	start     int // '<' 的位置
	end       int // '>' 之后的位置
	selfClose bool
}

// scanTags 扫描 html 里所有开始标签。script/style 的内容不特殊处理（解析层不会误命中）。
func scanTags(html string) []tag {
	var out []tag
	i := 0
	for {
		lt := strings.IndexByte(html[i:], '<')
		if lt < 0 {
			break
		}
		start := i + lt
		// 注释、doctype、结束标签
		rest := html[start:]
		if strings.HasPrefix(rest, "<!--") {
			if e := strings.Index(rest[4:], "-->"); e >= 0 {
				i = start + 4 + e + 3
			} else {
				break
			}
			continue
		}
		if len(rest) < 2 || rest[1] == '!' || rest[1] == '?' || rest[1] == '/' {
			if e := strings.IndexByte(rest, '>'); e >= 0 {
				i = start + e + 1
			} else {
				break
			}
			continue
		}
		// 标签名
		j := 1
		for j < len(rest) && isTagNameChar(rest[j]) {
			j++
		}
		if j == 1 {
			i = start + 1
			continue
		}
		name := strings.ToLower(rest[1:j])
		k := j
		var quote byte
		for k < len(rest) {
			c := rest[k]
			if quote != 0 {
				if c == quote {
					quote = 0
				}
				k++
				continue
			}
			if c == '"' || c == '\'' {
				quote = c
				k++
				continue
			}
			if c == '>' {
				break
			}
			k++
		}
		if k >= len(rest) {
			break
		}
		rawAttrs := rest[j:k]
		t := tag{
			name:  name,
			attrs: parseAttrs(rawAttrs),
			start: start,
			end:   start + k + 1,
		}
		t.selfClose = strings.HasSuffix(strings.TrimSpace(rawAttrs), "/")
		out = append(out, t)
		i = start + k + 1
	}
	return out
}

func isTagNameChar(c byte) bool {
	return c == '-' || c == ':' || c == '_' ||
		(c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

// parseAttrs 解析标签内的属性串。容忍 name="_b"content="x"（中间没有空格）、
// 单双引号、无引号、属性名大小写混杂。
func parseAttrs(s string) map[string]string {
	m := make(map[string]string, 8)
	i := 0
	n := len(s)
	for i < n {
		for i < n && isSpaceByte(s[i]) {
			i++
		}
		if i >= n {
			break
		}
		// 属性名
		ks := i
		for i < n && !isSpaceByte(s[i]) && s[i] != '=' && s[i] != '>' {
			i++
		}
		key := strings.ToLower(strings.TrimSpace(s[ks:i]))
		for i < n && isSpaceByte(s[i]) {
			i++
		}
		val := ""
		if i < n && s[i] == '=' {
			i++
			for i < n && isSpaceByte(s[i]) {
				i++
			}
			if i < n && (s[i] == '"' || s[i] == '\'') {
				q := s[i]
				i++
				vs := i
				for i < n && s[i] != q {
					i++
				}
				val = s[vs:i]
				if i < n {
					i++ // 跳过收尾引号
				}
			} else {
				vs := i
				for i < n && !isSpaceByte(s[i]) && s[i] != '>' {
					i++
				}
				val = s[vs:i]
			}
		}
		if key != "" {
			if _, exists := m[key]; !exists {
				m[key] = val
			}
		} else if i == ks {
			i++
		}
	}
	return m
}

func isSpaceByte(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\f' || c == '\v'
}

// attr 按优先级取第一个非空属性值。
func (t tag) attr(names ...string) string {
	for _, n := range names {
		if v, ok := t.attrs[n]; ok && v != "" {
			return v
		}
	}
	return ""
}

// innerText 取 html[s:e] 之间去掉所有标签后的文本，做实体解码并压缩空白。
func innerText(html string, s, e int) string {
	if s < 0 {
		s = 0
	}
	if e > len(html) || e <= s {
		return ""
	}
	return cleanText(html[s:e])
}

// cleanText 去标签 + 实体解码 + 压缩空白。
func cleanText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	in := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if in {
			if c == '>' {
				in = false
				b.WriteByte(' ')
			}
			continue
		}
		if c == '<' {
			in = true
			continue
		}
		b.WriteByte(c)
	}
	return collapseSpace(htmlUnescape(b.String()))
}

func collapseSpace(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	space := false
	for _, r := range s {
		if r == ' ' || r == '\t' || r == '\r' || r == '\n' || r == '\f' || r == 0xa0 || r == 0x3000 {
			space = true
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

// htmlUnescape 处理模板里常见的实体。
func htmlUnescape(s string) string {
	if !strings.Contains(s, "&") {
		return s
	}
	r := strings.NewReplacer(
		"&amp;", "&",
		"&lt;", "<",
		"&gt;", ">",
		"&quot;", `"`,
		"&#039;", "'",
		"&#39;", "'",
		"&apos;", "'",
		"&nbsp;", " ",
		"&mdash;", "—",
		"&ndash;", "–",
		"&hellip;", "…",
		"&middot;", "·",
	)
	s = r.Replace(s)
	if !strings.Contains(s, "&#") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == '&' && i+2 < len(s) && (s[i+1] == '#') {
			j := i + 2
			hex := false
			if j < len(s) && (s[j] == 'x' || s[j] == 'X') {
				hex = true
				j++
			}
			vs := j
			for j < len(s) && j-vs < 8 && isEntityDigit(s[j], hex) {
				j++
			}
			if j < len(s) && s[j] == ';' && j > vs {
				base := 10
				if hex {
					base = 16
				}
				if v, err := strconv.ParseInt(s[vs:j], base, 32); err == nil && v > 0 {
					b.WriteRune(rune(v))
					i = j + 1
					continue
				}
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func isEntityDigit(c byte, hex bool) bool {
	if c >= '0' && c <= '9' {
		return true
	}
	if hex && ((c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
		return true
	}
	return false
}
