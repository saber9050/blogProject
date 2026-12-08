package llmconfig

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"blog/pkg/llmclient"
)

// fakeOpenAI 起一个 OpenAI 兼容的假服务，行为由 handler 决定。
func fakeOpenAI(t *testing.T, handler func(w http.ResponseWriter, hasTools bool)) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		hasTools := strings.Contains(string(body), `"tools"`)
		handler(w, hasTools)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func replyText(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"id":"1","object":"chat.completion","created":0,"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
}

func replyToolCall(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"id":"1","object":"chat.completion","created":0,"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"","tool_calls":[{"id":"c1","type":"function","function":{"name":"probe_echo","arguments":"{\"text\":\"hello\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
}

func badRequest(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	_, _ = w.Write([]byte(`{"code":20015,"message":"\"messages\" in request are illegal."}`))
}

func cfgOf(srv *httptest.Server) llmclient.Config {
	return llmclient.Config{BaseURL: srv.URL, APIKey: "sk-test", Model: "m"}
}

// 支持：模型按指令返回 tool_calls
func TestProbeSupportsTools_Supported(t *testing.T) {
	srv := fakeOpenAI(t, func(w http.ResponseWriter, hasTools bool) {
		if hasTools {
			replyToolCall(w)
			return
		}
		replyText(w)
	})
	ok, err := probeSupportsTools(t.Context(), cfgOf(srv))
	if err != nil {
		t.Fatalf("不该有错误: %v", err)
	}
	if !ok {
		t.Fatal("模型返回了 tool_calls，应判定为支持")
	}
}

// 收下 tools 但从不调用（Qwen 这类）：返回文本 → 不支持，但**必须试满两次**。
//
// 小模型时灵时不灵：第一次不调、第二次调是常见情况。若第一次就定案
// 「不支持」，会把一个能用的模型从前台摘掉，而且没有重新检测的入口。
func TestProbeSupportsTools_AcceptsButNeverCalls(t *testing.T) {
	var calls int32
	srv := fakeOpenAI(t, func(w http.ResponseWriter, _ bool) {
		atomic.AddInt32(&calls, 1)
		replyText(w)
	})
	ok, err := probeSupportsTools(t.Context(), cfgOf(srv))
	if err != nil {
		t.Fatalf("不该有错误: %v", err)
	}
	if ok {
		t.Fatal("从不调用工具，应判定为不支持")
	}
	if got := atomic.LoadInt32(&calls); got != probeAttempts {
		t.Fatalf("「没调工具」应重试到 %d 次，实际请求 %d 次", probeAttempts, got)
	}
}

// 第一次不调、第二次调 → 判定支持（这条是重试的全部意义）
func TestProbeSupportsTools_SecondAttemptSucceeds(t *testing.T) {
	var calls int32
	srv := fakeOpenAI(t, func(w http.ResponseWriter, hasTools bool) {
		n := atomic.AddInt32(&calls, 1)
		if n == 1 || !hasTools {
			replyText(w)
			return
		}
		replyToolCall(w)
	})
	ok, err := probeSupportsTools(t.Context(), cfgOf(srv))
	if err != nil {
		t.Fatalf("不该有错误: %v", err)
	}
	if !ok {
		t.Fatal("第二次调用了工具，应判定为支持")
	}
}

// 带 tools 400、去掉 tools 正常（GLM-Z1 的实际表现）：判定不支持
func TestProbeSupportsTools_RejectsToolsOnly(t *testing.T) {
	var sawWithoutTools bool
	srv := fakeOpenAI(t, func(w http.ResponseWriter, hasTools bool) {
		if hasTools {
			badRequest(w)
			return
		}
		sawWithoutTools = true
		replyText(w)
	})
	ok, err := probeSupportsTools(t.Context(), cfgOf(srv))
	if err != nil {
		t.Fatalf("不该有错误: %v", err)
	}
	if ok {
		t.Fatal("带工具 400 且去掉工具能通，应判定为不支持")
	}
	if !sawWithoutTools {
		t.Fatal("4xx 时必须做一次「去掉工具」的对照请求")
	}
}

// 两次都 400（密钥/地址有问题）：结论不确定，必须返回 error，不能判成"不支持"
func TestProbeSupportsTools_InconclusiveWhenAlwaysRejected(t *testing.T) {
	srv := fakeOpenAI(t, func(w http.ResponseWriter, _ bool) {
		badRequest(w)
	})
	ok, err := probeSupportsTools(t.Context(), cfgOf(srv))
	if err == nil {
		t.Fatalf("两次都被拒且对照也失败，应返回不确定（err），实际 ok=%v err=nil", ok)
	}
	if ok {
		t.Fatal("不确定时不能判为支持")
	}
}

// 4xx 的判定只看状态码，不看文案：GLM 的 "messages illegal" 与工具无关，
// 必须靠对照请求区分，不能靠关键词匹配
func TestProbeSupportsTools_MessageTextDoesNotMatter(t *testing.T) {
	srv := fakeOpenAI(t, func(w http.ResponseWriter, hasTools bool) {
		if hasTools {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			// 文案里刻意不含 tool / function 字样
			_, _ = w.Write([]byte(`{"error":{"message":"messages illegal"}}`))
			return
		}
		replyText(w)
	})
	ok, err := probeSupportsTools(t.Context(), cfgOf(srv))
	if err != nil {
		t.Fatalf("不该有错误: %v", err)
	}
	if ok {
		t.Fatal("应判定为不支持")
	}
}

// 确保测试用的 JSON 本身是合法的（写错的话 httptest 只会在客户端解析时报奇怪的错）
func TestFakePayloadIsValidJSON(t *testing.T) {
	for _, raw := range []string{
		`{"id":"1","object":"chat.completion","created":0,"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`,
	} {
		var v map[string]any
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			t.Fatalf("假响应不是合法 JSON: %v", err)
		}
	}
}
