package ghfetch

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

// 直连失败时，GitHub 域的请求应自动经镜像重试；其它域不做镜像兜底。
func TestFallback(t *testing.T) {
	var calls []string
	base := roundFunc(func(r *http.Request) (*http.Response, error) {
		calls = append(calls, r.URL.String())
		if r.URL.Host == "github.com" {
			return nil, io.ErrUnexpectedEOF // 模拟直连被重置
		}
		// 镜像一跳正常应答
		return &http.Response{
			StatusCode: 200,
			Body:       io.NopCloser(strings.NewReader(`{"ok":true}`)),
			Header:     http.Header{},
		}, nil
	})
	tr := &Transport{Base: base, Mirror: "https://gh-proxy.com/"}

	resp, err := tr.RoundTrip(mustReq("https://github.com/yockii/work_tool/releases/latest/download/x.json"))
	if err != nil {
		t.Fatalf("镜像兜底失败: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != `{"ok":true}` {
		t.Fatalf("返回内容不对: %s", body)
	}
	if len(calls) != 2 {
		t.Fatalf("应调用底层两次（直连+镜像），实际 %d: %v", len(calls), calls)
	}
	if !strings.HasPrefix(calls[1], "https://gh-proxy.com/https://github.com/") {
		t.Fatalf("镜像 URL 拼接不对: %s", calls[1])
	}
}

// 直连返回明确 404 时不镜像（答复是真实的，重试只会同样 404）。
func TestNoFallbackOn404(t *testing.T) {
	calls := 0
	base := roundFunc(func(*http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 404, Body: http.NoBody}, nil
	})
	tr := &Transport{Base: base, Mirror: "https://gh-proxy.com/"}
	resp, err := tr.RoundTrip(mustReq("https://github.com/a/b"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if calls != 1 {
		t.Fatalf("404 不应触发镜像重试，实际调用了 %d 次", calls)
	}
}

// 直连对非 GitHub 域失败时不做镜像兜底。
func TestNoFallbackForOtherHosts(t *testing.T) {
	failing := roundFunc(func(*http.Request) (*http.Response, error) {
		return nil, io.ErrUnexpectedEOF
	})
	tr := &Transport{Base: failing, Mirror: "https://gh-proxy.com/"}
	if _, err := tr.RoundTrip(mustReq("https://example.com/x")); err == nil {
		t.Fatal("非 GitHub 域不应走镜像，应原样返回错误")
	}
}

// 直连 5xx 时也走镜像兜底。
func TestFallbackOn5xx(t *testing.T) {
	var calls []string
	base := roundFunc(func(r *http.Request) (*http.Response, error) {
		calls = append(calls, r.URL.String())
		if r.URL.Host == "github.com" {
			return &http.Response{StatusCode: 502, Body: http.NoBody, Header: http.Header{}}, nil
		}
		return &http.Response{
			StatusCode: 200,
			Body:       io.NopCloser(strings.NewReader(`ok`)),
			Header:     http.Header{},
		}, nil
	})
	tr := &Transport{Base: base, Mirror: "https://gh-proxy.com/"}
	resp, err := tr.RoundTrip(mustReq("https://github.com/a/b"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(calls) != 2 {
		t.Fatalf("5xx 应触发镜像重试，实际 %d: %v", len(calls), calls)
	}
}

type roundFunc func(*http.Request) (*http.Response, error)

func (f roundFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func mustReq(url string) *http.Request {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		panic(err)
	}
	return req
}
