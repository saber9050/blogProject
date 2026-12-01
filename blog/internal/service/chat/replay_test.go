package chat

import (
	"strings"
	"testing"

	"blog/internal/model/entity"

	"github.com/cloudwego/eino/schema"
)

// TestHistoryToMessagesSkipsNoRetrieval 零检索的助手消息不能进历史。
//
// 为什么要专门守这条：它的内容是「没能读取到文章内容」的固定提示
// （修复前的版本里甚至是模型凭标题编的）。留在上下文里，模型可能把上一轮的
// 编造当成自己说过的事实继续推演——幻觉会一轮轮累积，而表现完全正常，
// 只有对着原文才能发现。
func TestHistoryToMessagesSkipsNoRetrieval(t *testing.T) {
	list := []*entity.ChatMessage{
		{ID: 1, Role: entity.ChatRoleUser, Content: "这篇文章讲了什么？"},
		{ID: 2, Role: entity.ChatRoleAssistant, Content: "编的内容", NoRetrieval: true},
		{ID: 3, Role: entity.ChatRoleUser, Content: "那第三点呢？"},
	}

	msgs := historyToMessages(list)

	// 零检索的助手消息连同它配对的提问一起丢，只剩后面那条孤立的 user
	if len(msgs) != 1 {
		t.Fatalf("应只剩 1 条（提问与零检索回答成对丢弃），实际 %d 条", len(msgs))
	}
	for _, m := range msgs {
		if strings.Contains(m.Content, "编的内容") {
			t.Fatal("零检索的助手内容泄漏进了历史")
		}
	}
}

// TestHistoryToMessagesDropsRefusedPair 跑题消息**连同提问一起**不进历史。
//
// 这里推翻了早先的判断（原注释写「拒答进历史让模型知道边界被踩过」）。
// 线上反例：一个会话里连问 6 句，第 1 句被判无关之后，后面 5 句全部不检索、
// 一律「未作答」——拒答文案在上下文里形成了负面示范，模型一路拒答下下去。
// 拒答内容本身是固定模板，没有可复用信息，留着只有坏处。
func TestHistoryToMessagesDropsRefusedPair(t *testing.T) {
	list := []*entity.ChatMessage{
		{ID: 1, Role: entity.ChatRoleUser, Content: "今天天气怎么样？"},
		{ID: 2, Role: entity.ChatRoleAssistant, Content: OffTopicReply, Refused: true},
		{ID: 3, Role: entity.ChatRoleUser, Content: "那这篇文章讲了什么？"},
	}

	got := historyToMessages(list)
	// 只剩最后那条还没被回答的提问
	if len(got) != 1 {
		t.Fatalf("拒答消息应连同提问一起丢弃，实际 %d 条", len(got))
	}
	if got[0].Role != schema.User || got[0].Content != "那这篇文章讲了什么？" {
		t.Fatalf("应保留未配对的最后一条提问，实际 %+v", got[0])
	}
	for _, m := range got {
		if m.Content == OffTopicReply {
			t.Fatal("拒答文案不该进历史")
		}
	}
}

// TestBuildReplayText 回放文本的拼装。
func TestBuildReplayText(t *testing.T) {
	t.Run("空列表返回空串", func(t *testing.T) {
		if got := buildReplayText(nil, 3000); got != "" {
			t.Fatalf("期望空串，实际 %q", got)
		}
	})

	t.Run("检索失败的空 content 被跳过", func(t *testing.T) {
		list := []*entity.ChatToolMessage{
			{Round: 1, Content: ""},
			{Round: 2, Content: "第一段资料"},
		}
		got := buildReplayText(list, 3000)
		if !strings.Contains(got, "第一段资料") {
			t.Fatalf("应包含第二轮的资料，实际 %q", got)
		}
	})

	t.Run("必须带上可能过时的说明", func(t *testing.T) {
		// 少了这句，模型会把上一轮的资料当「当前文章内容」直接复述，
		// 而文章可能已经改过——这是静默的错答。
		got := buildReplayText([]*entity.ChatToolMessage{{Round: 1, Content: "x"}}, 3000)
		if !strings.Contains(got, "过时") {
			t.Fatalf("缺少「可能过时」的说明：%q", got)
		}
		if !strings.Contains(got, "重新检索") {
			t.Fatalf("缺少「重新检索」的要求：%q", got)
		}
	})

	t.Run("总字数不超过预算", func(t *testing.T) {
		// 每段 1000 字，预算 2500：只能装下前两段（第二段被截）
		var list []*entity.ChatToolMessage
		for i := 0; i < 5; i++ {
			list = append(list, &entity.ChatToolMessage{
				Round:   i + 1,
				Content: strings.Repeat("a", 1000),
			})
		}
		got := buildReplayText(list, 2500)
		// 掐掉说明头之后，正文不应超过 2500 字
		body := got[strings.Index(got, "\n\n")+2:]
		if n := len([]rune(body)); n > 2500 {
			t.Fatalf("正文 %d 字，超过预算 2500", n)
		}
	})
}
