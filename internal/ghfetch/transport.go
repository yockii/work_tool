// Package ghfetch 提供“直连优先、镜像兜底”的 GitHub HTTP 访问。
// 这台机器直连 GitHub 的 release-assets CDN 经常超时，失败时自动改走
// gh-proxy.com 镜像重试一次（URL 前缀形式）。
package ghfetch

import (
	"net/http"
	"net/url"
	"strings"
)

// Mirror 是 GitHub 的镜像前缀（实测可用，2026-12-18）。
const Mirror = "https://gh-proxy.com/"

// ghHosts 走镜像兜底的 GitHub 域（含跳转后的资产 CDN 域）。
var ghHosts = map[string]bool{
	"github.com":                           true,
	"objects.githubusercontent.com":        true,
	"release-assets.githubusercontent.com": true,
	"raw.githubusercontent.com":            true,
}

// Transport 是可注入 http.Client 的 RoundTripper。
// 直连成功（含 4xx 的明确答复）原样返回；网络错误或 5xx 且目标属于
// GitHub 域时，改经镜像前缀重试一次。
type Transport struct {
	// Base 为底层传输；nil 时用 http.DefaultTransport。
	Base http.RoundTripper
	// Mirror 为镜像前缀；空时用默认的 DefaultMirror。
	Mirror string
}

// DefaultMirror 是默认的 GitHub 镜像前缀（实测可用，2026-12-18）。
const DefaultMirror = "https://gh-proxy.com/"

func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.Base
	if base == nil {
		base = http.DefaultTransport
	}
	mirror := t.Mirror
	if mirror != "" && !strings.HasSuffix(mirror, "/") {
		mirror += "/"
	}
	if mirror == "" {
		mirror = DefaultMirror
	}

	resp, err := base.RoundTrip(req)
	if err == nil && resp.StatusCode < 500 {
		return resp, nil // 直连成功（4xx 是明确答复，不镜像）
	}
	if !ghHosts[req.URL.Host] {
		if err != nil {
			return nil, err
		}
		return resp, nil
	}
	if err == nil {
		resp.Body.Close()
	}

	// 经镜像重试：<镜像前缀>/<原始完整 URL>
	proxied, perr := url.Parse(mirror + req.URL.String())
	if perr != nil {
		if err != nil {
			return nil, err
		}
		return resp, nil
	}
	req2 := req.Clone(req.Context())
	req2.URL = proxied
	req2.Host = proxied.Host
	return base.RoundTrip(req2)
}
