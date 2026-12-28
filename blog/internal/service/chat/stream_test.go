package chat

import (
	"context"
	"strings"
	"testing"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"
)

// 这组测试直接构造 ADK 事件流喂给 consumeAgentStream，不依赖模型、不依赖数据库。
//
// 为什么值得单独测：事件映射是本模块最容易写错、且错了最难发现的一层。
// 写错的表现不是报错，而是「前端只看到最终答案、没有检索进度」或者
// 「tool 事件和 delta 顺序颠倒」——这类问题在真实调用里要盯很久才看得出来，
// 而构造事件只需要几行。
//
// 三类事件靠 MessageOutput.Role 区分（不是猜内容）：
//   - Assistant + ToolCalls  → tool start
//   - Tool                   → tool end
//   - Assistant + Content    → delta

// recordSink 记录收到的事件顺序，用于断言。
type recordSink struct {
	events []string
	deltas string
}

func (r *recordSink) OnMeta(MetaEvent) error { r.events = append(r.events, "meta"); return nil }

func (r *recordSink) OnToolStart(round int, name, query string) error {
	r.events = append(r.events, "tool_start:"+name+":"+query)
	return nil
}

func (r *recordSink) OnToolEnd(round, hits, chars int, articles []string) error {
	r.events = append(r.events, "tool_end")
	return nil
}

func (r *recordSink) OnDelta(text string) error {
	r.events = append(r.events, "delta")
	r.deltas += text
	return nil
}

func (r *recordSink) OnError(code int, message string, partial bool) error {
	r.events = append(r.events, "error")
	return nil
}

func assistantEvent(chunks ...*schema.Message) *adk.AgentEvent {
	return &adk.AgentEvent{Output: &adk.AgentOutput{
		MessageOutput: &adk.MessageVariant{
			IsStreaming:   true,
			MessageStream: schema.StreamReaderFromArray(chunks),
			Role:          schema.Assistant,
		},
	}}
}

func toolEvent(content string) *adk.AgentEvent {
	return &adk.AgentEvent{Output: &adk.AgentOutput{
		MessageOutput: &adk.MessageVariant{
			IsStreaming: false,
			Message:     &schema.Message{Role: schema.Tool, Content: content},
			Role:        schema.Tool,
		},
	}}
}

func TestConsumeAgentStreamToolThenAnswer(t *testing.T) {
	iter, gen := adk.NewAsyncIteratorPair[*adk.AgentEvent]()

	// 轮 1：模型决定检索（只带 ToolCall，没有正文）
	gen.Send(assistantEvent(&schema.Message{
		Role: schema.Assistant,
		ToolCalls: []schema.ToolCall{{
			ID:       "call-1",
			Function: schema.FunctionCall{Name: searchToolName, Arguments: `{"query":"Stream 消费组"}`},
		}},
	}))
	// 工具结果
	gen.Send(toolEvent("[1] 《Redis 发布订阅和 Stream》· 二，Stream\n正文……"))
	// 轮 2：模型输出正文
	gen.Send(assistantEvent(
		&schema.Message{Role: schema.Assistant, Content: "两者的"},
		&schema.Message{Role: schema.Assistant, Content: "定位不同。"},
	))
	gen.Close()

	sink := &recordSink{}
	sc := &Scope{CurrentArticleID: 12, CurrentArticleTitle: "本文", RefTitles: map[uint]string{}}
	// tool 自身会累加 Rounds/ToolCalls，这里模拟它执行过一次。
	// ⚠️ 必须连 ToolCalls 一起模拟：零检索守卫看的就是它，
	// 只设 Rounds 会被判定成「没检索过」，正文直接被替换成固定文案。
	sc.rounds.Store(1)
	sc.toolCalls.Store(1)

	res := consumeAgentStream(context.Background(), iter, sink, sc)

	// 注意：只有 1 个 delta。拒答守卫会缓冲前 40 字（此回答才 8 字），
	// 到 flush 时一次性吐出——这是刻意的代价，换来的是「不会先闪半截标记再被替换」。
	want := []string{"tool_start:search_article_context:Stream 消费组", "tool_end", "delta"}
	if len(sink.events) != len(want) {
		t.Fatalf("事件序列不符:\n got %v\nwant %v", sink.events, want)
	}
	for i := range want {
		if sink.events[i] != want[i] {
			t.Fatalf("第 %d 个事件不符:\n got %v\nwant %v", i, sink.events, want)
		}
	}
	if res.content != "两者的定位不同。" {
		t.Fatalf("拼出的正文不对: %q", res.content)
	}
	if res.err != nil {
		t.Fatalf("不应有错误: %v", res.err)
	}
}

// TestConsumeAgentStreamNoRetrieval 零检索守卫。
//
// 这是本模块最重要的一条防线：模型的上下文里**只有文章标题，没有正文**
// （见 buildMessages）。一次检索都没发生时，它输出的任何"文章内容"都是
// 顺着标题编的，还会仿照消息前缀说"出自《xxx》"——用户完全分辨不出来。
//
// 所以这里断言的是「最终落库/展示的内容被替换」，而不是「一个字都没发出去」。
//
// ⚠️ 判定时机在 2026-12-01 改过：原来的实现是「第一个正文 delta 到达时若
// ToolCalls==0 就定性」，会把「模型先说一句『我先查一下』再发 tool_call」这种
// 正常行为整轮丢掉（OpenAI 协议允许 content 与 tool_calls 同轮并存）。
// 现在改到流结束按全程计数判定，代价是编造内容可能已经推给前端——
// 由 done 事件带最终 content 覆盖气泡来兜底，宁可闪一下也不误杀正常答案。
func TestConsumeAgentStreamNoRetrieval(t *testing.T) {
	iter, gen := adk.NewAsyncIteratorPair[*adk.AgentEvent]()
	gen.Send(assistantEvent(
		&schema.Message{Role: schema.Assistant, Content: "这篇文章主要介绍了 Go 语言中处理 Web"},
		&schema.Message{Role: schema.Assistant, Content: "表单的方法，出自《goweb表单》。"},
	))
	gen.Close()

	sink := &recordSink{}
	res := consumeAgentStream(context.Background(), iter, sink, &Scope{})

	if !res.noRetrieval {
		t.Fatal("一次检索都没有，应判定为 noRetrieval")
	}
	if res.content != NoRetrievalReply {
		t.Fatalf("编造的内容必须被整段替换，实际: %q", res.content)
	}
	if res.content == sink.deltas {
		t.Fatal("落库内容应与已推送的 delta 不同（前端要靠 done 的 content 覆盖）")
	}
}

// TestConsumeAgentStreamKeepsAnswerAfterToolCall 先说话、后检索不能被误杀。
//
// 这是改判定时机的直接理由：模型可能在同一轮里输出一句「我先查一下」，
// 然后才发 tool_call。旧逻辑在那一句话之后就定性 noRetrieval，
// 于是后面完整的检索与答案被整段丢弃。
func TestConsumeAgentStreamKeepsAnswerAfterToolCall(t *testing.T) {
	iter, gen := adk.NewAsyncIteratorPair[*adk.AgentEvent]()
	gen.Send(assistantEvent(&schema.Message{Role: schema.Assistant, Content: "我先查一下这篇文章。\n"}))
	gen.Send(assistantEvent(&schema.Message{Role: schema.Assistant, Content: "文章讲的是 Stream 消费组。"}))
	gen.Close()

	sink := &recordSink{}
	sc := &Scope{}
	sc.toolCalls.Store(1) // 模拟本轮确实执行过检索
	res := consumeAgentStream(context.Background(), iter, sink, sc)

	if res.noRetrieval {
		t.Fatal("发生过检索就绝不能判成零检索")
	}
	if !strings.Contains(res.content, "Stream 消费组") {
		t.Fatalf("正常答案被误杀了: %q", res.content)
	}
}

// TestConsumeAgentStreamRefusedBeforeNoRetrieval 拒答优先于零检索。
//
// 跑题时本来就不会调工具，ToolCalls 同样是 0。如果顺序反了，
// 「问天气」会被说成「没读到文章」，用户会以为站点坏了。
func TestConsumeAgentStreamRefusedBeforeNoRetrieval(t *testing.T) {
	iter, gen := adk.NewAsyncIteratorPair[*adk.AgentEvent]()
	gen.Send(assistantEvent(&schema.Message{Role: schema.Assistant, Content: offTopicMarker}))
	gen.Close()

	sink := &recordSink{}
	res := consumeAgentStream(context.Background(), iter, sink, &Scope{})

	if !res.refused {
		t.Fatal("应判定为跑题")
	}
	if res.noRetrieval {
		t.Fatal("跑题不该被判成「没检索到资料」")
	}
	if res.content != OffTopicReply {
		t.Fatalf("文案应为拒答文案，实际: %q", res.content)
	}
}

func TestConsumeAgentStreamError(t *testing.T) {
	iter, gen := adk.NewAsyncIteratorPair[*adk.AgentEvent]()
	gen.Send(assistantEvent(&schema.Message{Role: schema.Assistant, Content: "已经生成了一部分"}))
	gen.Send(&adk.AgentEvent{Err: context.DeadlineExceeded})
	gen.Close()

	sink := &recordSink{}
	// 已检索过才谈得上"保留已生成内容"：零检索的内容本来就该被替换
	sc := &Scope{}
	sc.toolCalls.Store(1)
	res := consumeAgentStream(context.Background(), iter, sink, sc)

	// 关键：出错时**已生成的内容不能丢**，否则用户既白等又白烧 token
	if res.content != "已经生成了一部分" {
		t.Fatalf("出错时已生成内容应为 %q，实际 %q", "已经生成了一部分", res.content)
	}
	if res.err == nil {
		t.Fatal("应记录错误")
	}
}

// intPtr 取地址的小工具（schema.ToolCall.Index 是 *int）
func intPtr(v int) *int { return &v }

// TestConsumeAgentStreamFragmentedToolCalls 流式 tool_call 是**分片**的。
//
// OpenAI 协议里 delta.tool_calls 是增量：第一个 chunk 带 id 和 function.name，
// 后续 chunk 只带 arguments 片段（name 为空、id 也为空）。
// eino-ext 把每个 chunk 原样转成一个 schema.ToolCall（chat_model.go 的
// toMessageToolCalls），Index 字段专门用来标识「这是第几个调用的哪一片」。
//
// 原实现把每个分片都 append 进一个切片再逐个发 tool_start，
// 于是**一次检索会被前端显示成 2~3 条**，编号也跟着乱。
// 用户看到的就是「检索 4 次却列出了 6 条」。
func TestConsumeAgentStreamFragmentedToolCalls(t *testing.T) {
	iter, gen := adk.NewAsyncIteratorPair[*adk.AgentEvent]()

	// 同一个 tool_call 被拆成 3 片
	gen.Send(assistantEvent(
		&schema.Message{Role: schema.Assistant, ToolCalls: []schema.ToolCall{{
			Index:    intPtr(0),
			ID:       "call_1",
			Type:     "function",
			Function: schema.FunctionCall{Name: searchToolName, Arguments: ""},
		}}},
		&schema.Message{Role: schema.Assistant, ToolCalls: []schema.ToolCall{{
			Index:    intPtr(0),
			Function: schema.FunctionCall{Arguments: `{"query":"表单`},
		}}},
		&schema.Message{Role: schema.Assistant, ToolCalls: []schema.ToolCall{{
			Index:    intPtr(0),
			Function: schema.FunctionCall{Arguments: `验证"}`},
		}}},
	))
	gen.Close()

	sink := &recordSink{}
	sc := &Scope{CurrentArticleID: 1, CurrentArticleTitle: "本文"}
	res := consumeAgentStream(context.Background(), iter, sink, sc)
	_ = res

	starts := 0
	for _, e := range sink.events {
		if strings.HasPrefix(e, "tool_start:") {
			starts++
		}
	}
	if starts != 1 {
		t.Fatalf("一个 tool_call 被拆成 3 片，只应发 1 次 tool_start，实际 %d 次: %v", starts, sink.events)
	}

	// 合并后应该能拿到完整的 query，而不是只拿到第一片（空串）
	for _, e := range sink.events {
		if strings.HasPrefix(e, "tool_start:") {
			if !strings.Contains(e, "表单验证") {
				t.Fatalf("分片参数未合并，拿到的 query 不完整: %q", e)
			}
		}
	}
}
