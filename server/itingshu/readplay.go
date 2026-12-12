package itingshu

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// bodySnippet 截取响应前 160 字节用于错误信息/日志（转成合法 UTF-8）。
func bodySnippet(data []byte) string {
	const max = 160
	if len(data) > max {
		data = data[:max]
	}
	return strings.ToValidUTF8(string(data), "?")
}

// 取音频地址走移动站（www 的 /api/mapi/play 已失效返回 404）：
//
//	GET  https://m.itingshu.net/play/{bookid}_{seq}_{cid}.html   → meta _b/_p/_c
//	POST https://m.itingshu.net/api/key/readplay                  → audioUrl
//
// 注意 _c 是一次性 salt：必须用同一页面里读到的值做 sign 头与 encodedData 的 salt。
const readPlayURL = "https://m.itingshu.net/api/key/readplay"

type readPlayInfo struct {
	PreInfo  *readPlayNeighbor `json:"preinfo"`
	NextInfo *readPlayNeighbor `json:"nextinfo"`
}

type readPlayNeighbor struct {
	ID   json.RawMessage `json:"id"`
	Name string          `json:"name"`
	URL  string          `json:"url"`
}

type readPlayResponse struct {
	Status   int          `json:"status"`
	AudioURL string       `json:"audioUrl"`
	Sign     string       `json:"sign"`
	Name     string       `json:"name"`
	Info     readPlayInfo `json:"info"`
}

// rawID 把 nextinfo.id 这种“字符串或数字”字段统一成字符串。
func (n *readPlayNeighbor) rawID() string {
	if n == nil || len(n.ID) == 0 || string(n.ID) == "null" {
		return ""
	}
	var s string
	if err := json.Unmarshal(n.ID, &s); err == nil {
		return s
	}
	return strings.Trim(string(n.ID), `"`)
}

// Audio 取章节音频直链。playURL 只接受站内 /play/ 路径或 www/m 的播放页。
//
// _c 是一次性 salt：站点会校验它和播放页会话是否匹配；不匹配时 readplay 会返回
// 一个“回显请求体”的 JSON 数组而不是音频地址。遇到这种情况重新取一份播放页
// （拿新的 _c）再试一次；移动站偶发 403 时也会在冷却后重试。
func (c *Client) Audio(ctx context.Context, playURL string) (Audio, error) {
	_, mobileURL, ok := NormalizePlayURL(playURL)
	if !ok {
		return Audio{}, newError("BADARG", "url 必须是 /play/… 或 itingshu.net 的播放页")
	}
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		body, err := c.get(ctx, mobileURL, true, "https://m.itingshu.net/")
		if err != nil {
			lastErr = err
			if IsCode(err, "WAF") && attempt == 0 {
				c.logf("移动站播放页被拦截，冷却后重试一次")
				continue
			}
			return Audio{}, err
		}
		pm, perr := ParsePlayMeta(string(body))
		c.setLastPlay(body)
		if herr := HintError(string(body)); herr != nil {
			lastErr = herr
			if attempt == 0 && (IsCode(herr, "WAF") || IsCode(herr, "RATE")) {
				c.logf("播放页返回提示页（%v），冷却后重试一次", herr)
				continue
			}
			return Audio{}, herr
		}
		if perr != nil {
			c.logf("播放页缺少 meta（页面 %d 字节）: %s", len(body), MetaDebug(string(body), 400))
			return Audio{}, newError("PARSE", "播放页缺少 _b/_p/_c 参数（站点可能改版或被拦截）")
		}
		salts := SaltVariants(string(body))
		c.logf("播放页 meta: _b=%q _p=%q _c=%q（页面共 %d 个 _c）", pm.NovelID, pm.ChapterID, pm.Salt, len(salts))
		out, err := c.readPlay(ctx, pm, mobileURL)
		if err == nil {
			if out.Name == "" {
				out.Name = pm.Title
			}
			return out, nil
		}
		c.logf("readplay 失败（_c=%q）: %v；页面 meta 片段: %s", pm.Salt, err, MetaDebug(string(body), 600))
		lastErr = err
		if attempt == 0 && (IsCode(err, "PARSE") || IsCode(err, "WAF")) {
			c.logf("readplay 被拒，重新取播放页（换新 salt）再试一次")
			continue
		}
		return Audio{}, err
	}
	if lastErr == nil {
		lastErr = newError("NET", "取音频地址失败")
	}
	return Audio{}, lastErr
}

// readPlay 调移动站 readplay。encodedData = base64(encodeURIComponent(JSON))，sign 头 = _c。
func (c *Client) readPlay(ctx context.Context, pm PlayMeta, referer string) (Audio, error) {
	encoded := EncodePlayBody(pm.NovelID, pm.ChapterID, pm.Salt)
	payload := `{"encodedData":"` + encoded + `"}`
	var lastErr error
	for attempt := 0; attempt <= 2; attempt++ {
		if attempt > 0 {
			if err := sleepCtx(ctx, time.Duration(attempt)*1500*time.Millisecond); err != nil {
				return Audio{}, err
			}
		}
		if err := c.wait(ctx); err != nil {
			return Audio{}, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, readPlayURL, strings.NewReader(payload))
		if err != nil {
			return Audio{}, newError("INTERNAL", "构造 readplay 请求失败")
		}
		setXHRHeaders(req, mobileUA, referer, "https://m.itingshu.net")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("sign", pm.Salt)
		resp, err := c.web.Do(req)
		if err != nil {
			lastErr = &Error{Code: "NET", Message: "readplay 请求失败: " + err.Error(), Err: err}
			continue
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxHTMLBytes))
		resp.Body.Close()
		if resp.StatusCode == http.StatusForbidden || resp.StatusCode == 521 {
			c.cooldown()
			return Audio{}, &Error{
				Code:    "WAF",
				Message: "站点校验拦截（" + strconv.Itoa(resp.StatusCode) + "），已冷却 60 秒后重试",
				Status:  resp.StatusCode,
			}
		}
		if resp.StatusCode != http.StatusOK {
			lastErr = &Error{Code: "NET", Message: "readplay 返回异常状态: " + strconv.Itoa(resp.StatusCode), Status: resp.StatusCode}
			continue
		}
		if readErr != nil {
			lastErr = &Error{Code: "NET", Message: "读取 readplay 响应失败", Err: readErr}
			continue
		}
		parsed, perr := ParseReadPlayResponse(data)
		if perr != nil {
			c.logf("readplay 响应异常（HTTP %d，%d 字节）: %q", resp.StatusCode, len(data), bodySnippet(data))
			// status != 200 或响应结构不对：换 salt 也没用，直接返回（由 Audio 换一份播放页重试）。
			return Audio{}, perr
		}
		c.setStatus("ok")
		return parsed, nil
	}
	if lastErr == nil {
		lastErr = newError("NET", "readplay 请求失败")
	}
	return Audio{}, lastErr
}

// ParseReadPlayResponse 把 readplay 的 JSON 响应映射成契约里的 Audio 结构。
// next.cid 优先从 nextinfo.url 的 /play/{bookid}_{seq}_{cid}.html 里取（真实 cid），
// url 缺失时退回 nextinfo.id（站点的混淆 id）。
func ParseReadPlayResponse(data []byte) (Audio, error) {
	// 有些 WAF/代理会在 JSON 前塞 UTF-8 BOM。
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	var resp readPlayResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return Audio{}, &Error{
			Code:    "PARSE",
			Message: fmt.Sprintf("readplay 响应不是合法 JSON: %q", bodySnippet(data)),
			Err:     err,
		}
	}
	if resp.Status != 200 {
		return Audio{}, &Error{
			Code:    "NOTFOUND",
			Message: fmt.Sprintf("readplay 返回 status=%d（可能是该章下架或接口改版）", resp.Status),
		}
	}
	if !strings.HasPrefix(resp.AudioURL, "https://") && !strings.HasPrefix(resp.AudioURL, "http://") {
		return Audio{}, newError("PARSE", "readplay 没有返回有效音频地址")
	}
	out := Audio{AudioURL: resp.AudioURL, Name: resp.Name}
	if resp.Info.NextInfo != nil {
		out.Next.URL = resp.Info.NextInfo.URL
		if _, _, cid, ok := ParsePlayPath(out.Next.URL); ok {
			out.Next.CID = cid
		} else {
			out.Next.CID = resp.Info.NextInfo.rawID()
		}
	}
	return out, nil
}
