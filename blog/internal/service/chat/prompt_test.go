package chat

import (
	"strings"
	"testing"

	"blog/internal/model/entity"
)

func msg(role, content string) *entity.ChatMessage {
	return &entity.ChatMessage{Role: role, Content: content}
}

func TestHistorySkipsFailedMessages(t *testing.T) {
	list := []*entity.ChatMessage{
		msg(entity.ChatRoleUser, "问题一"),
		{Role: entity.ChatRoleAssistant, Content: "半截回答", Error: "上游调用超时"},
		msg(entity.ChatRoleUser, "问题二"),
		{Role: entity.ChatRoleAssistant, Content: "完整回答"},
	}
	out := historyToMessages(list)
	// 「问题一 + 失败回答」整对丢弃，只剩「问题二 + 完整回答」
	if len(out) != 2 {
		t.Fatalf("失败消息应连提问一起跳过，实际留下 %d 条", len(out))
	}
	if out[0].Content != "问题二" {
		t.Fatalf("留下的应是后一组问答，实际首条 %q", out[0].Content)
	}
	for _, m := range out {
		if m.Content == "半截回答" {
			t.Fatal("失败消息不该进历史：模型会把自己的失败输出当成事实")
		}
	}
}

func TestHistoryKeepsInterruptedAnswer(t *testing.T) {
	// 用户主动停止：error 为空、内容有价值，必须保留（可能接着那半句继续问）
	list := []*entity.ChatMessage{
		msg(entity.ChatRoleUser, "问题"),
		{Role: entity.ChatRoleAssistant, Content: "说到一半", Interrupted: true},
	}
	out := historyToMessages(list)
	if len(out) != 2 || out[1].Content != "说到一半" {
		t.Fatalf("中断的回答应保留，实际 %+v", out)
	}
}

func TestHistoryClipsLongMessage(t *testing.T) {
	long := strings.Repeat("长", 5000) + "尾部标记"
	list := []*entity.ChatMessage{{Role: entity.ChatRoleAssistant, Content: long}}
	out := historyToMessages(list)
	if len(out) != 1 {
		t.Fatalf("实际 %d 条", len(out))
	}
	got := out[0].Content
	if n := len([]rune(got)); n > historyMsgMaxRunes {
		t.Fatalf("单条应被截断到 %d 以内，实际 %d", historyMsgMaxRunes, n)
	}
	if !strings.HasPrefix(got, "长") {
		t.Fatal("应保留开头")
	}
	if !strings.HasSuffix(got, "尾部标记") {
		t.Fatal("应保留结尾")
	}
}

func TestHistoryDropsOldestByBudget(t *testing.T) {
	// 10 条各 500 字 = 5000 字，超过 2000 预算 → 只留最后几条
	list := make([]*entity.ChatMessage, 0, 10)
	for i := 0; i < 10; i++ {
		role := entity.ChatRoleUser
		if i%2 == 1 {
			role = entity.ChatRoleAssistant
		}
		list = append(list, msg(role, strings.Repeat("字", 500)))
	}
	out := historyToMessages(list)
	total := 0
	for _, m := range out {
		total += len([]rune(m.Content))
	}
	if total > historyMaxRunes {
		t.Fatalf("历史总字数应 ≤ %d，实际 %d", historyMaxRunes, total)
	}
	if len(out) == 0 {
		t.Fatal("不该把历史全丢光")
	}
	// 丢的必须是旧的那一端：留下的是列表尾部
	if len(out) >= len(list) {
		t.Fatalf("应丢掉最旧的历史，实际保留 %d/%d", len(out), len(list))
	}
}
