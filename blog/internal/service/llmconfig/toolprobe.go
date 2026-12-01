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
	// probeAttempts 探测次数。2 次是成本与稳定性的折中：实测 Qwen2.5-7B 这类
	// 小模型不稳定（有时调工具、有时反问用户），一次判死会把能用的模型摘掉。
	probeAttempts = 2
	// probeMaxTokens 探测请求的输出上限。模型若选择"直接回答"而不是调用工具，
	// 不限制它就会按供应商默认上限生成（GLM 实测可写上千字），白烧 token。
	probeMaxTokens = 64
)

// probeSupportsTools 判断模型是否真的会调用工具。
//
// 判定表（这是本函数的全部行为，改之前先看这张表）：
//
//	带工具请求成功 + 有 tool_calls   → 支持（true, nil）
//	带工具请求成功 + 没有 tool_calls → 不支持（false, nil）
//	带工具被 4xx，去掉工具能通       → 不支持（false, nil）
//	带工具被 4xx，去掉工具也失败     → 不确定（false, err），**不写库**
//	网络/超时                        → 再试一次，仍失败则不确定
//
// 为什么「4xx 不能直接算不支持」：硅基流动对 GLM-Z1 带 tools 的请求回的是
// `400 "messages" in request are illegal`——文案跟工具毫无关系，只在去掉 tools
// 后才正常。而密钥过期、模型下线同样是 4xx，却与工具能力无关。
// 不做对照就把它们当成「不支持」，等于悄悄把一个能用的模型从前台摘掉。
func probeSupportsTools(ctx context.Context, cfg llmclient.Config) (bool, error) {
	for i := 0; i < probeAttempts; i++ {
		ok, decisive, err := probeOnce(ctx, cfg)
		if decisive {
			return ok, nil
		}
		// 不确定（网络/超时）：再试一次；两次都不确定才算失败
		if ctx.Err() != nil {
			return false, err
		}
	}
	return false, fmt.Errorf("探测未能得出结论（网络或超时）")
}

// probeOnce 发一次带工具的最小请求，必要时做「去掉工具」的对照。
// 返回 (是否调用了工具, 结论是否确定, 错误)。
func probeOnce(ctx context.Context, cfg llmclient.Config) (bool, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	cm, err := newProbeModel(ctx, cfg, true)
	if err != nil {
		return false, false, err
	}

	msg, err := cm.Generate(ctx, probeMessages())
	if err != nil {
		if !llmclient.IsClientRejection(err) {
			// 网络/超时：结论不确定
			return false, false, err
		}
		// 4xx：必须做对照才能判断是不是工具的锅
		if probeWithoutTools(ctx, cfg) {
			// 去掉工具就通 → 是这个模型/网关不接受 tools
			return false, true, nil
		}
		// 去掉工具也不通 → 凭据/地址/模型名的问题，与工具能力无关，不写库
		return false, false, err
	}
	if msg == nil {
		return false, true, nil
	}
	return len(msg.ToolCalls) > 0, true, nil
}

// probeWithoutTools 不带工具的最小连通性请求，用于 4xx 时的对照。
func probeWithoutTools(ctx context.Context, cfg llmclient.Config) bool {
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

// runToolProbe 探测并把结果写回配置。
//
// 只 warn 不返回错误：探测失败（超时/网络）不能影响配置本身的保存，
// 字段保持 nil，管理员可以稍后手动点「检测工具」再试。
//
// 用 recover 兜住 panic：这是个游离的 goroutine，一旦 panic 会带走整个进程。
func (s *llmConfigService) runToolProbe(id uint, cfg llmclient.Config) {
	defer func() {
		if r := recover(); r != nil {
			logger.Error("工具能力探测 panic", zap.Uint("model_config_id", id), zap.Any("panic", r))
		}
	}()

	supported, err := probeSupportsTools(context.Background(), cfg)
	if err != nil {
		// 只记分类，不落原始错误串（上游响应里可能回显 key 片段）
		logger.Warn("工具能力探测未得出结论，结果留空（不影响使用）",
			zap.Uint("model_config_id", id),
			zap.String("model", cfg.Model),
			zap.Bool("client_rejected", llmclient.IsClientRejection(err)))
		return
	}
	if err := s.repo.UpdateFields(id, map[string]interface{}{"supports_tools": supported}); err != nil {
		logger.Warn("写回工具能力探测结果失败", zap.Uint("model_config_id", id), zap.Error(err))
		return
	}
	logger.Info("工具能力探测完成",
		zap.Uint("model_config_id", id), zap.String("model", cfg.Model), zap.Bool("supports_tools", supported))
}
