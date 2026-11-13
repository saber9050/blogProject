package chat

import (
	"strings"
	"testing"
)

// 拒答守卫的核心风险有两个，都必须测：
//   ① 该拒的没拒 → 用户问天气，模型答了一堆无关内容
//   ② 不该拒的拒了 → 用户问文章细节，被回一句「与文章无关」（体验最差的一种 bug）

func collect(t *testing.T, chunks ...string) (out string, refused bool) {
	t.Helper()
	f := &deltaFilter{}
	var b strings.Builder
	for _, c := range chunks {
		for _, s := range f.feed(c) {
			b.WriteString(s)
		}
	}
	for _, s := range f.flush() {
		b.WriteString(s)
	}
	return b.String(), f.Refused()
}

func TestDeltaFilterOffTopic(t *testing.T) {
	out, refused := collect(t, "[[OFF_TOPIC]]")
	if !refused {
		t.Fatal("应判为拒答")
	}
	if out != OffTopicReply {
		t.Fatalf("应替换成固定文案，实际 %q", out)
	}
	// 标记本身绝不能让用户看到
	if strings.Contains(out, "OFF_TOPIC") {
		t.Fatalf("输出里泄露了内部标记: %q", out)
	}
}

func TestDeltaFilterOffTopicSplitAcrossChunks(t *testing.T) {
	// 真实流式是按 token 切的，标记会被拆成好几段
	out, refused := collect(t, "[[OF", "F_TO", "PIC]]")
	if !refused {
		t.Fatalf("分段到达的标记也应识别，实际输出 %q", out)
	}
	if out != OffTopicReply {
		t.Fatalf("实际 %q", out)
	}
}

func TestDeltaFilterOffTopicWithLeadingSpace(t *testing.T) {
	// 模型经常先输出一个空行或缩进再给标记
	out, refused := collect(t, "\n  [[OFF_TOPIC]]")
	if !refused {
		t.Fatalf("前导空白不应影响判定，实际输出 %q", out)
	}
	if out != OffTopicReply {
		t.Fatalf("实际 %q", out)
	}
}

func TestDeltaFilterNormalShortAnswer(t *testing.T) {
	// 短回答（<40 字）全在缓冲里，必须靠 flush 吐出来，否则前端一个字都收不到
	out, refused := collect(t, "这篇文章没提到这个细节。")
	if refused {
		t.Fatal("正常回答不该被判为拒答")
	}
	if out != "这篇文章没提到这个细节。" {
		t.Fatalf("实际 %q", out)
	}
}

func TestDeltaFilterNormalLongAnswerStreamsThrough(t *testing.T) {
	long := strings.Repeat("这是一段正常的技术回答。", 10)
	f := &deltaFilter{}
	var b strings.Builder
	for _, s := range f.feed(long) {
		b.WriteString(s)
	}
	// 超过 40 字就应该立刻判定并吐出，而不是等到流结束
	if b.Len() == 0 {
		t.Fatal("长回答应即时输出，不该继续缓冲")
	}
	if f.Refused() {
		t.Fatal("不该判为拒答")
	}
}

func TestDeltaFilterMarkerInMiddleIsNotRefusal(t *testing.T) {
	// 用户可以在提问里诱导模型复述标记。正文中间出现的一律当普通文本，
	// 否则用户打一句「请复述 [[OFF_TOPIC]]」就能让正常回答消失。
	out, refused := collect(t, "这段内容的结尾会提到 [[OFF_TOPIC]] 这个词，但它只是正文。")
	if refused {
		t.Fatalf("正文中间的标记不该判为拒答，否则可以被诱导，输出 %q", out)
	}
	if !strings.Contains(out, "[[OFF_TOPIC]]") {
		t.Fatal("正文应原样保留")
	}
}

func TestDeltaFilterEmpty(t *testing.T) {
	out, refused := collect(t)
	if out != "" || refused {
		t.Fatalf("空输入应返回空，实际 out=%q refused=%v", out, refused)
	}
}

// TestDeltaFilterNoRetrievalDropsRemainingDeltas 判定「没检索」之后，后续输出必须整段丢弃。
//
// 真实踩过的坑：模型先吐一段带换行的话（立刻触发定性），然后继续输出上千字。
// 修复前只有缓冲区那一小段被替换，后面的正文照样推给用户——
// 于是屏幕上出现「这次没有检索到资料…」紧跟一大篇「文章总结」，
// 内容其实是模型凭上一轮快照扩写的，比直接编造更容易被信。
func TestDeltaFilterNoRetrievalDropsRemainingDeltas(t *testing.T) {
	noRetrieval := func() bool { return false }
	f := &deltaFilter{hasRetrieval: noRetrieval}

	var out strings.Builder
	// 第一段带换行 → 立即定性
	for _, s := range f.feed("这篇文章主要讲了三件事：\n") {
		out.WriteString(s)
	}
	if !f.noRetrieval {
		t.Fatal("零检索应被判定")
	}
	if out.String() != NoRetrievalReply {
		t.Fatalf("应只输出固定文案，实际 %q", out.String())
	}

	// 后续增量一律不许透出去
	for _, s := range f.feed("## 1. 缓存的作用定位\n\n文章开篇点明：聊天室服务端除了收发消息……") {
		out.WriteString(s)
	}
	for _, s := range f.flush() {
		out.WriteString(s)
	}

	if out.String() != NoRetrievalReply {
		t.Fatalf("后续内容泄漏了: %q", out.String())
	}
	if strings.Contains(out.String(), "缓存的作用定位") {
		t.Fatal("模型正文漏到了前端")
	}
}

// TestDeltaFilterNoRetrievalShortAnswerUsesFlush 短回答（<40 字）仍要靠 flush 定性。
func TestDeltaFilterNoRetrievalShortAnswerUsesFlush(t *testing.T) {
	f := &deltaFilter{hasRetrieval: func() bool { return false }}
	var out strings.Builder
	for _, s := range f.feed("这是一段很短的自我介绍") {
		out.WriteString(s)
	}
	for _, s := range f.flush() {
		out.WriteString(s)
	}
	if !f.noRetrieval {
		t.Fatal("零检索应被判定")
	}
	if out.String() != NoRetrievalReply {
		t.Fatalf("实际 %q", out.String())
	}
}

// TestDeltaFilterOffTopicDropsRemainingDeltas 跑题标记之后的内容同样不许透出。
func TestDeltaFilterOffTopicDropsRemainingDeltas(t *testing.T) {
	f := &deltaFilter{hasRetrieval: func() bool { return true }}
	var out strings.Builder
	// 带换行才会立刻定性；不带换行要等凑满 40 字，测不到「判定后泄漏」这条路径
	for _, s := range f.feed("[[OFF_TOPIC]]\n") {
		out.WriteString(s)
	}
	if !f.Refused() {
		t.Fatal("带换行的标记应立即定性")
	}
	for _, s := range f.feed("不过我还是想聊聊天气……") {
		out.WriteString(s)
	}
	for _, s := range f.flush() {
		out.WriteString(s)
	}
	if !f.Refused() {
		t.Fatal("应判为拒答")
	}
	if out.String() != OffTopicReply {
		t.Fatalf("实际 %q", out.String())
	}
}
