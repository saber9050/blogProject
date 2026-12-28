package llmconfig

import (
	"context"
	"fmt"
	"time"

	"blog/pkg/llmclient"
	"blog/pkg/logger"

	"github.com/cloudwego/eino-ext/components/model/openai"
	"github.com/cloudwego/eino/schema"
	"go.uber.org/zap"
)

// probeToolName 探测用的假工具名。
//
// 刻意用一个与业务无关的名字：探测只关心「这个模型会不会按指令调用工具」，
// 用 search_article_context 会让某些顺着工具描述去"检索"的模型产生额外行为。
const probeToolName = "probe_echo"

const (
	// probeTimeout 单次探测的总超时。
	// 25s 不是随手写的：实测 GLM-Z1 不带 tools 时要 16~25 秒才吐第一个字，
	// 给 10 秒会把「慢但能用」的模型误判成不支持。
	probeTimeout = 25 * time.Second
	// toolProbeBudget 整个探测（含两次尝试与 4xx 对照）的总预算。
	//
	// 30s 是跟「保存」这条链路的其它耗时挤出来的：testConn 上限 15s + 探测 30s
	// ≈ 45s，前端 axios 是 60s，留 15s 余量。再往上加会让「保存」按钮先超时，
	// 而超时后探测还会跑完并入库，用户重试就多出一条重复配置。
	toolProbeBudget = 30 * time.Second
	// probeAttempts 探测次数。2 次是成本与稳定性的折中：实测 Qwen2.5-7B 这类
	// 小模型不稳定（有时调工具、有时反问用户），一次判死会把能用的模型摘掉。
	probeAttempts = 2
	// probeMaxTokens 探测请求的输出上限。模型若选择"直接回答"而不是调用工具，
	// 不限制它就会按供应商默认上限生成（GLM 实测可写上千字），白烧 token。
	probeMaxTokens = 64
)

// probeVerdict 单次探测的结论类型。
//
// 分成四种而不是「是/否」：只有区分开「没调工具（可能只是这次采样偷懒）」与
// 「明确拒绝工具」，才知道该不该重试。
type probeVerdict int

const (
	// verdictSupported 调用了工具
	verdictSupported probeVerdict = iota
	// verdictNoToolCall 收下 tools 但没调用 —— 可能是采样波动，值得再试一次
	verdictNoToolCall
	// verdictRejected 带 tools 被拒、去掉 tools 能通：确定性不支持，重试没意义
	verdictRejected
	// verdictUnknown 网络/超时/对照也失败：结论不可靠，不能写库
	verdictUnknown
)

// probeSupportsTools 判断模型是否真的会调用工具。
//
// 判定表：
//
//	任一次调用工具                        → 支持
//	带工具被拒且去掉工具能通              → 不支持（确定性，不重试）
//	两次都只是"没调工具"                  → 不支持（不是网络问题，是它不肯调）
//	出现网络/超时且没有一次明确"没调"      → 结论不确定（不写库）
//
// ⚠️ 原来的实现只要 probeOnce 说「确定」就直接返回，于是「没调工具」这种
// 可重试的结论也会立刻定案，probeAttempts=2 形同虚设。实测 Qwen2.5-7B
// 正是这种时灵时不灵的模型：第一次不调、第二次调。
func probeSupportsTools(ctx context.Context, cfg llmclient.Config) (bool, error) {
	noToolCall := false
	unknown := false

	for i := 0; i < probeAttempts; i++ {
		v, err := probeOnce(ctx, cfg)
		switch v {
		case verdictSupported:
			return true, nil
		case verdictRejected:
			// 4xx + 去掉工具能通 = 该网关根本不接受 tools，再试也是同样结果
			return false, nil
		case verdictNoToolCall:
			noToolCall = true
		default:
			unknown = true
		}
		if err != nil && ctx.Err() != nil {
			return false, err
		}
	}

	if noToolCall {
		return false, nil
	}
	if unknown {
		return false, fmt.Errorf("探测未能得出结论（网络或超时）")
	}
	return false, nil
}

// probeOnce 发一次带工具的最小请求，必要时做「去掉工具」的对照。
func probeOnce(ctx context.Context, cfg llmclient.Config) (probeVerdict, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	cm, err := newProbeModel(ctx, cfg, true)
	if err != nil {
		return verdictUnknown, err
	}

	msg, err := cm.Generate(ctx, probeMessages())
	if err != nil {
		if !llmclient.IsClientRejection(err) {
			return verdictUnknown, err
		}
		// 4xx：必须做对照才能判断是不是工具的锅。
		// ⚠️ 对照用**独立 ctx**：主探测的 25s 预算可能已经被上游慢响应吃掉大半，
		// 复用它会让对照必然超时，从而把「模型不接 tools」误判成「凭据有问题」。
		if probeWithoutTools(cfg) {
			return verdictRejected, nil
		}
		return verdictUnknown, err
	}
	if msg == nil {
		return verdictNoToolCall, nil
	}
	if len(msg.ToolCalls) > 0 {
		return verdictSupported, nil
	}
	return verdictNoToolCall, nil
}

// probeWithoutTools 不带工具的最小连通性请求，用于 4xx 时的对照。
func probeWithoutTools(cfg llmclient.Config) bool {
	// 独立 15s：只验证「不带工具能不能通」，不需要等模型写长文
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	cm, err := newProbeModel(ctx, cfg, false)
	if err != nil {
		return false
	}
	_, err = cm.Generate(ctx, []*schema.Message{schema.UserMessage("hi")})
	return err == nil
}

// newProbeModel 构造探测用的客户端。withTools 决定是否绑定假工具。
func newProbeModel(ctx context.Context, cfg llmclient.Config, withTools bool) (*openai.ChatModel, error) {
	mt := probeMaxTokens
	cm, err := openai.NewChatModel(ctx, &openai.ChatModelConfig{
		BaseURL:   cfg.BaseURL,
		APIKey:    cfg.APIKey,
		Model:     cfg.Model,
		MaxTokens: &mt,
	})
	if err != nil {
		return nil, err
	}
	if !withTools {
		return cm, nil
	}
	tool := &schema.ToolInfo{
		Name: probeToolName,
		Desc: "把用户给的文本原样回传。",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"text": {Type: schema.String, Desc: "要回传的文本"},
		}),
	}
	if err := cm.BindTools([]*schema.ToolInfo{tool}); err != nil {
		return nil, err
	}
	return cm, nil
}

func probeMessages() []*schema.Message {
	return []*schema.Message{
		schema.SystemMessage("你必须先调用 probe_echo 工具，不要直接回答用户。"),
		schema.UserMessage("把 hello 原样回传。"),
	}
}

// detectToolsSupport 在「新建前测试」里确认对话模型的工具调用能力。
//
// 返回 nil 表示没得出结论（超时/网络/凭据问题）：此时**不写库**，
// 字段保持 NULL，前台按「未探测」放行。把不确定当成「不支持」会误摘能用的模型。
func detectToolsSupport(cfg llmclient.Config) *bool {
	ctx, cancel := context.WithTimeout(context.Background(), toolProbeBudget)
	defer cancel()

	ok, err := probeSupportsTools(ctx, cfg)
	if err != nil {
		logger.Warn("工具能力探测未得出结论，字段留空（不影响保存）",
			zap.String("model", cfg.Model),
			zap.Bool("client_rejected", llmclient.IsClientRejection(err)))
		return nil
	}
	logger.Info("工具能力探测完成", zap.String("model", cfg.Model), zap.Bool("supports_tools", ok))
	return &ok
}
