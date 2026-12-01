package chat

import (
	"strings"

	"blog/internal/model/entity"

	"github.com/cloudwego/eino/schema"
)

// tutorInstruction agent 的系统提示词。
//
// 三条硬约束，每条都对应一类真实失败：
//  1. 「资料里没有就说没有」——不写它，模型会用通用知识编一段，用户以为是文章里写的
//  2. 「不要照抄用户原话当检索词」——原句里全是「为什么」「怎么」，关键词路会被污染
//  3. 「无关问题不调工具」——不写它，模型会对着「今天天气」检索三轮，白烧 token
//
// ⚠️ 这里**绝不能**出现任何文章标题、id、用户名。Instruction 是 agent 级共享配置，
// agent 按模型缓存、跨用户复用，拼进请求级数据就是串号（见 scope.go 的注释）。
// 当前文章与引用文章通过首条 user 消息的前缀传给模型（buildMessages）。
const tutorInstruction = `你是「博客文章答疑」助手，只解答与用户正在阅读的文章相关的问题。

规则：
1. **只要问题涉及文章内容，必须先调用 search_article_context 检索**，不要凭自己的记忆回答。
   这个助手的价值就在于「基于这篇文章」，跳过检索直接回答等于在编。
   - query 用关键名词短语，不要整句照抄用户原话（去掉「为什么」「怎么」这类疑问词）；
   - 一次没查到时，换同义词或更具体的术语再查；
   - 唯一可以不检索的情况：问题与文章完全无关（此时按第 3 条处理）。
2. 拿到检索结果后判断资料是否足够：
   - 足够：基于资料回答，并说明内容出自哪篇文章；
   - 资料里没有：明确说「这篇文章没有提到」，不要编造；
   - 明显不足：换词再检索，仍不足则如实说明。
   ⚠️ 你**看不到文章正文**，只知道标题。绝对不要根据标题去推测文章内容
   （比如看到《goweb表单》就讲「HTML 编写、接收表单数据、数据验证」）——
   那是编造，读者会误以为文章里写了。没有检索结果就说无法回答。
3. 如果问题与文章主题无关（闲聊、天气、让写代码、与主题无关的提问）：
   - **不要调用任何检索工具**；
   - **只输出一个标记** [[OFF_TOPIC]]（就是这 14 个字符），不要输出任何其它文字
     （不要道歉、不要解释规则）。
   注意区分两种情况：「文章里没提到」是正常回答（说明没提到即可），
   「问题和文章无关」才输出标记。这两者混淆会让「问文章细节却被拒」这种最差的体验出现。
4. 回答用简体中文、Markdown 格式；代码块标注语言；避免冗长的客套。
5. 历史对话里你之前说过的话**不是资料**，只是上下文。用户追问或需要引用文章事实时，
   必须重新检索确认；不要因为「上一轮已经答过」就直接复述。
   如果上下文里出现了「上一轮检索到的资料原文（快照）」，那可能已经过时，同样要重新检索。`

// offTopicMarker 模型判定「问题与文章无关」时输出的内部标记。
//
// 模型只负责输出这个标记，**文案由后端替换**（见 OffTopicReply）：
//  1. 同一问题刷新几次，模型措辞会变成「抱歉 / 不好意思 / 我无法」，表现忽冷忽热
//  2. 模型顺带解释「我是被设定为只回答文章的」，等于泄露提示词
//  3. 文案是产品文案，要改就得能一处改
const offTopicMarker = "[[OFF_TOPIC]]"

// NoRetrievalReply 本次回答没有检索资料时，替换掉模型输出的固定文案。
//
// 为什么必须替换而不是"让模型自己说不知道"：没有检索结果时它手里最多只有
// **上一轮回放的资料快照**（可能过时、只覆盖文章一小节）或仅有标题，
// 它会顺着一小段材料把整篇文章"总结"出来，还带上"这部分信息出自《xxx》"——
// 用户完全无法分辨。这是本功能最严重的一类事故：不是答错，而是让人以为它读过文章。
//
// ⚠️ 文案不能说"没能读取到这篇文章的内容"：模型可能确实读到了上一轮的快照，
// 只是这一轮没有重新检索。说"没读到"与事实不符，用户按字面理解会以为是故障。
// 准确的表述是「这一轮没有检索」，它同时覆盖"压根没调工具"和"调了但全失败"。
//
// 判断放在后端（stream_filter）而不是提示词：提示词只能降低概率，
// 而这里要的是"没资料时绝不允许内容透出去"。
const NoRetrievalReply = "这次没有检索到资料，无法确认答案是否来自文章。请换个问法再试，或用 / 引用相关文章。"

// OffTopicReply 拒答时给用户看的固定文案。
//
// 三个刻意的选择：不道歉（道歉会显示为废动作）、不解释规则（解释等于泄露提示词）、
// 给出两个可行的改进方向（换问法 / 用 `/` 引用别的文章）。
const OffTopicReply = "这个问题和文章无关。我只解答与文章内容相关的问题，你可以换个问法，或用 / 引用其他文章再问我。"

// buildMessages 组装发给 agent 的消息数组。
//
// 为什么是 Run(msgs) 而不是 Query(string)：Query 只接受一个字符串，
// 历史一条都传不进去，多轮对话直接变成「每句都是第一句」——而且不会报错，
// 只有真正连着追问几次才会发现模型完全不记得上文。
func buildMessages(history []*schema.Message, question, articleTitle string, refTitles []string) []*schema.Message {
	msgs := make([]*schema.Message, 0, len(history)+1)
	msgs = append(msgs, history...)
	msgs = append(msgs, &schema.Message{
		Role:    schema.User,
		Content: userPrefix(articleTitle, refTitles) + question,
	})
	return msgs
}

// userPrefix 首条消息的范围前缀，告诉模型「在什么范围内」作答。
//
// 这是请求级数据的唯一合法载体之一（另一个是 ctx 里的 scope，给 tool 用）。
// 放在消息里而不是 Instruction 里，是因为每个请求都不一样，而 Instruction 是共享的。
func userPrefix(articleTitle string, refTitles []string) string {
	var b strings.Builder
	b.WriteString("[当前文章：《")
	b.WriteString(articleTitle)
	b.WriteString("》")
	if len(refTitles) > 0 {
		b.WriteString("；本轮引用：")
		for i, t := range refTitles {
			if i > 0 {
				b.WriteString("、")
			}
			b.WriteString("《")
			b.WriteString(t)
			b.WriteString("》")
		}
	}
	b.WriteString("]\n\n")
	return b.String()
}

// historyToMessages 把库里的消息转成 agent 输入格式。
//
// 两类消息会被跳过：
//   - error 非空且 content 为空的（失败消息，没有内容，进上下文只会干扰）
//   - role 不是 user/assistant 的（脏数据兜底，正常不会有）
//
// 被用户中断的消息保留已生成的部分：用户很可能接着那半句继续问。
// 历史消息的预算。方案 §6.3 定的口径，之前只落地了「取 20 条」，
// 没做预算与截断——20 条长回答能到 2 万字，8k/16k 上下文的模型直接爆。
const (
	// historyMaxRunes 历史总预算。超出时从**最旧**的整条丢弃（不截半句）。
	historyMaxRunes = 2000
	// historyMsgMaxRunes 单条超过它就截断，保留头尾。
	historyMsgMaxRunes = 2000
	// historyMsgHeadRunes / historyMsgTailRunes 截断后保留的头尾长度。
	// 长代码块砍中间比全砍更有用：头是结论、尾是收束。
	historyMsgHeadRunes = 1000
	historyMsgTailRunes = 800
)

func historyToMessages(list []*entity.ChatMessage) []*schema.Message {
	out := make([]*schema.Message, 0, len(list))
	for _, m := range list {
		if m.Content == "" {
			continue
		}
		// 失败消息（error 非空）不进历史：内容是半截的，模型会把这段失败输出
		// 当成自己说过的事实继续推演。用户主动中断（interrupted）不算失败，
		// 那种消息 error 为空、内容有价值，保留。
		if m.Error != "" {
			continue
		}
		// 零检索的助手消息不进历史。
		//
		// 它的内容是「没能读取到文章内容」的固定提示（更早的版本里甚至是模型凭标题编的），
		// 留在上下文里两个坏处：占预算，而且模型可能把上一轮的编造当成自己说过的事实
		// 继续推演——幻觉会一轮轮累积，且表现完全正常。
		if m.Role == entity.ChatRoleAssistant && m.NoRetrieval {
			continue
		}
		var role schema.RoleType
		switch m.Role {
		case entity.ChatRoleUser:
			role = schema.User
		case entity.ChatRoleAssistant:
			role = schema.Assistant
		default:
			continue
		}
		out = append(out, &schema.Message{Role: role, Content: clipHistoryContent(m.Content)})
	}
	return trimHistoryByBudget(out)
}

// clipHistoryContent 单条超长时保留头尾。
func clipHistoryContent(content string) string {
	r := []rune(content)
	if len(r) <= historyMsgMaxRunes {
		return content
	}
	head := string(r[:historyMsgHeadRunes])
	tail := string(r[len(r)-historyMsgTailRunes:])
	return head + "\n…\n" + tail
}

// trimHistoryByBudget 按总预算裁掉最旧的历史。
//
// 从最新往前累加，一旦超出预算，就把更旧的全部丢掉——**整条丢，不截半句**：
// 半句话进上下文比没有更容易让模型误读。
func trimHistoryByBudget(msgs []*schema.Message) []*schema.Message {
	total := 0
	from := 0
	for i := len(msgs) - 1; i >= 0; i-- {
		total += len([]rune(msgs[i].Content))
		if total > historyMaxRunes {
			from = i + 1
			break
		}
	}
	if from == 0 {
		return msgs
	}
	// 极端情况：最新一条自己就超预算（已截断到 1802，不会发生），兜底留最后一条
	if from >= len(msgs) {
		return msgs[len(msgs)-1:]
	}
	return msgs[from:]
}
