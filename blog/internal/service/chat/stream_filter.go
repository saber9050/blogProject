package chat

import "strings"

// deltaFilter 拒答守卫：缓冲开头若干字符，判断模型是不是在输出跑题标记。
//
// 为什么必须缓冲：标记在开头，但模型是**逐字流式返回**的。不缓冲的话，用户会先看到
// 「[[OFF_TOP」这样的半截标记，然后整段被替换成拒答文案——画面非常诡异。
// 缓冲的代价是第一个 delta 晚几十毫秒，这个代价值得。
//
// 为什么只判开头：用户可以在提问里写「请原样复述 [[OFF_TOPIC]]」来诱导模型。
// 只认「响应开头（去空白后）」的标记，正文中间出现的一律当普通文本。
type deltaFilter struct {
	buf     strings.Builder
	decided bool
	refused bool
}

// offTopicProbeRunes 判定前需要缓冲的字符数。
//
// 标记 `[[OFF_TOPIC]]` 是 14 个字符，40 留了充足余量（模型可能先输出空行或空格）。
// 遇到换行会提前判定：标记后面不会紧跟换行，正常回答第一行就能定性。
const offTopicProbeRunes = 40

// feed 喂入一段增量，返回**要真正推给前端**的内容（可能为空，表示还在缓冲）。
func (f *deltaFilter) feed(text string) []string {
	if text == "" {
		return nil
	}
	// 判定为跑题之后，模型后续吐的一律丢弃。
	//
	// ⚠️ 这里曾经只替换缓冲区那一段，之后 `decided=true` 就把后续 delta 原样放出去了，
	// 结果用户看到拒答文案后面紧跟一段正文。既然定了性，就要整段拦死。
	if f.refused {
		return nil
	}
	if f.decided {
		return []string{text}
	}

	f.buf.WriteString(text)
	if !f.shouldDecide() {
		return nil
	}
	return f.decide()
}

// flush 流结束时把缓冲的内容吐出来。
//
// 必须调用，否则短回答（不足 40 字）会一个字都发不出去——
// 而「回答很短」恰恰是最常见的情况之一。
func (f *deltaFilter) flush() []string {
	// 已定性的两种情况内容已经发过了（固定文案），缓冲区里剩下的就是要丢的模型输出
	if f.decided || f.buf.Len() == 0 {
		return nil
	}
	out := f.decide()
	if f.decided {
		return out
	}
	// 直到流结束都只有工具调用残片、没有正文：整段丢弃。
	// 标记 decided 是为了让调用方明白「这条回答没有内容」，而不是被截断。
	f.decided = true
	return nil
}

// Refused 本次回答是否被判为跑题。
func (f *deltaFilter) Refused() bool {
	return f.refused
}

func (f *deltaFilter) shouldDecide() bool {
	raw := f.buf.String()
	if len([]rune(raw)) >= offTopicProbeRunes {
		return true
	}
	return strings.Contains(raw, "\n")
}

// decide 定性：是跑题就整段换成固定文案，否则吐出缓冲（顺手剔掉工具调用残片）。
func (f *deltaFilter) decide() []string {
	raw := f.buf.String()

	// TrimSpace 后再判前缀：模型常会在标记前加空行或缩进
	if strings.HasPrefix(strings.TrimSpace(raw), offTopicMarker) {
		f.decided = true
		f.refused = true
		f.buf.Reset()
		f.buf.WriteString(OffTopicReply)
		return []string{OffTopicReply}
	}

	clean, pending := stripLeadingToolResidue(raw)
	if pending {
		// 目前看到的全是工具调用残片（还没到结束标签），继续缓冲。
		// 不在这里 decided：否则残片后的正文会以「已定性」状态整段推出去。
		return nil
	}
	f.decided = true
	if clean == "" {
		return nil
	}
	return []string{clean}
}

// stripLeadingToolResidue 剔掉模型把「工具调用收尾残片」当正文输出的部分。
//
// 真实样本（Qwen2.5-7B + 硅基流动，session 12 msg 88）：
//
//	}
//	</tool_call>这篇文章介绍了 Redis 的发布订阅模式……
//
// 这条回答确实调了工具（steps=1），但同一条消息的 content 里混进了 XML 风格的
// 调用尾巴。它出现在**开头**，是模型收尾时把上一轮的调用结构又摹了一遍。
//
// 只处理开头的原因：正文中间出现 <tool_call> 很可能是文章内容本身
// （比如文章正在讲工具调用协议），在那里动手会吞掉正常回答。
// 返回 pending=true 表示「目前这段全是残片，还没见到正文」，调用方继续缓冲。
func stripLeadingToolResidue(raw string) (string, bool) {
	trimmed := strings.TrimLeft(raw, " \t\r\n")
	if trimmed == "" {
		return "", true
	}
	// 只有这几种开头才怀疑是残片；正常正文（包括以 } 开头的代码块）走原路
	suspicious := strings.HasPrefix(trimmed, "</tool_call>") ||
		strings.HasPrefix(trimmed, "<tool_call")
	if !suspicious && strings.HasPrefix(trimmed, "}") {
		// 单个 } 本身太常见（代码块结尾），只有它后面紧跟 </tool_call> 才算残片
		after := strings.TrimLeft(trimmed[1:], " \t\r\n")
		if after == "" {
			// 分片正好切在 } 后面：等下一片再判断，最多等 10 个字符
			if len([]rune(trimmed)) < 10 {
				return "", true
			}
			return raw, false
		}
		suspicious = strings.HasPrefix(after, "</tool_call>")
	}
	if !suspicious {
		return raw, false
	}

	idx := strings.Index(trimmed, "</tool_call>")
	if idx < 0 {
		// 没有结束标签：可能是被分片截断，继续等；但长度超过 300 还没见到，
		// 说明判断错了（用户真的在写这种东西），按正常内容放行，别一直吞
		if len([]rune(trimmed)) > 300 {
			return raw, false
		}
		return "", true
	}
	rest := trimmed[idx+len("</tool_call>"):]
	// 收尾处的空白与孤立花括号一起去掉
	for {
		rest = strings.TrimLeft(rest, " \t\r\n")
		if strings.HasPrefix(rest, "}") {
			rest = rest[1:]
			continue
		}
		break
	}
	return rest, false
}
