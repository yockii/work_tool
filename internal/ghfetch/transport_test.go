package ghfetch

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// 直连失败时，GitHub 域的请求应自动经镜像重试；其它域不做镜像兜底。
func TestFallback(t *testing.T) {
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 镜像收到的路径是“前缀 + 原始完整 URL”
		if r.URL.Path == "/https://github.com/yockii/work_tool/releases/latest/download/x.json" {
			w.Write([]byte(`{"ok":true}`))
			return
		}
		w.WriteHeader(404)
	}))
	defer mirror.Close()

	failing := roundFunc(func(*http.Request) (*http.Response, error) {
		return nil, io.ErrUnexpectedEOF // 模拟直连被重置
	})
	tr := &Transport{Base: failing, Mirror: mirror.URL}

	// GitHub 域：直连挂 → 镜像兜底成功
	resp, err := tr.RoundTrip(mustReq("https://github.com/yockii/work_tool/releases/latest/download/x.json"))
	if err != nil {
		t.Fatalf("镜像兜底失败: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != `{"ok":true}` {
		t.Fatalf("镜像返回内容不对: %s", body)
	}

	// 非 GitHub 域：不镜像，直连错误原样返回
	_, err = tr.RoundTrip(mustReq("https://example.com/x"))
	if err == nil {
		t.Fatal("非 GitHub 域不应走镜像")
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

type roundFunc func(*http.Request) (*http.Response, error)

func (f roundFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func mustReq(url string) *http.Request {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		panic(err)
	}
	return req
}
