package itingshu

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"time"

	utls "github.com/refraction-networking/utls"
	"golang.org/x/net/http2"
)

// 站点在 Cloudflare 后面，按 TLS 指纹（JA3/JA4）识别客户端：Go 标准库 crypto/tls
// 会被稳定 403（"Your request was blocked."），而 Chrome 指纹可以正常通过。
// 因此网页/接口请求统一走 uTLS 伪装 Chrome + HTTP/2；下载音频的 CDN 不在 CF 后面，
// 继续用标准库（见 plainTransport）。

const siteDialTimeout = 20 * time.Second

// newChromeH2Transport 返回伪装 Chrome TLS 指纹的 HTTP/2 Transport。
func newChromeH2Transport() *http2.Transport {
	return &http2.Transport{
		DialTLSContext: func(ctx context.Context, network, addr string, _ *tls.Config) (net.Conn, error) {
			conn, err := dialTLSChrome(ctx, network, addr, []string{"h2"})
			if err != nil {
				return nil, err
			}
			return conn, nil
		},
	}
}

// newChromeH1Transport 是回退方案：同样伪装 Chrome 指纹，但只协商 HTTP/1.1。
// 站点哪天不再提供 h2 时，h2 Transport 会失败，由 fallbackTransport 自动切换过来。
func newChromeH1Transport() *http.Transport {
	return &http.Transport{
		Proxy:               nil, // 设备上不需要代理，也避免读到宿主的 HTTP_PROXY
		ForceAttemptHTTP2:   false,
		DisableKeepAlives:   false,
		MaxIdleConns:        8,
		IdleConnTimeout:     60 * time.Second,
		TLSHandshakeTimeout: siteDialTimeout,
		DialTLSContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return dialTLSChrome(ctx, network, addr, []string{"http/1.1"})
		},
	}
}

// dialTLSChrome 用 uTLS 的 Chrome 指纹完成 TLS 握手。
func dialTLSChrome(ctx context.Context, network, addr string, nextProtos []string) (net.Conn, error) {
	raw, err := (&net.Dialer{Timeout: siteDialTimeout}).DialContext(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		raw.Close()
		return nil, err
	}
	cfg := &utls.Config{
		ServerName: host,
		NextProtos: nextProtos,
	}
	conn := utls.UClient(raw, cfg, utls.HelloChrome_Auto)
	if err := conn.HandshakeContext(ctx); err != nil {
		raw.Close()
		return nil, err
	}
	return conn, nil
}

// fallbackTransport 先走 h2；连接层失败（例如对端不支持 h2）再走 h1 重试一次。
// 业务层错误（403/404 等）不会触发回退，避免把一次请求打成两次业务调用。
type fallbackTransport struct {
	primary  http.RoundTripper
	fallback http.RoundTripper
}

func newSiteRoundTripper() http.RoundTripper {
	return &fallbackTransport{
		primary:  newChromeH2Transport(),
		fallback: newChromeH1Transport(),
	}
}

func (t *fallbackTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := t.primary.RoundTrip(r)
	if err == nil {
		return resp, nil
	}
	r2 := r.Clone(r.Context())
	if r.GetBody != nil {
		body, berr := r.GetBody()
		if berr != nil {
			return nil, err
		}
		r2.Body = body
	}
	return t.fallback.RoundTrip(r2)
}

// plainTransport 是标准库 Transport（不伪装 TLS），给音频 CDN 这类不在 CF 后面的主机用。
func plainTransport() *http.Transport {
	return &http.Transport{
		Proxy:               nil,
		ForceAttemptHTTP2:   true,
		MaxIdleConns:        4,
		IdleConnTimeout:     60 * time.Second,
		TLSHandshakeTimeout: siteDialTimeout,
	}
}
