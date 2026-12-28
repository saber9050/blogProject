package llmclient

import "strings"

// IsClientRejection 判断错误是不是「4xx：请求本身被拒绝」。
//
// 用途有两处，都是「别把确定性的失败当成可重试的抖动」：
//   - 模型调用重试：4xx 说明这次请求被上游明确拒绝，同一模型重试必然同样失败
//   - 工具能力探测：带 tools 的请求被 400（实测硅基流动 GLM-Z1 回
//     `"messages" in request are illegal`，去掉 tools 就正常），
//     这种网关错误只能靠「带 tools 打一次」发现
//
// 为什么按字符串判断而不是类型断言：eino / eino-ext 的错误在中间层被层层包装过，
// 到我们手里已经不是 *openai.APIError 了，但错误串里保留了 `status code: 400`。
func IsClientRejection(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, code := range []string{
		"status code: 400", "status code: 401", "status code: 403",
		"status code: 404", "status code: 422",
	} {
		if strings.Contains(msg, code) {
			return true
		}
	}
	return false
}
