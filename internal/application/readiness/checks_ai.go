package readiness

import "strings"

// checkAITextConfigured 评估 AI 文本模型的连接参数是否完整。
// 判定只看「是否已配置」结论，不读取服务地址、模型名与密钥明文，因此零 token、零出站请求。
// bundle 是已读取的本地事实包；返回值是「AI 文本模型参数已配置」结论，参数不完整时阻塞开卖。
func checkAITextConfigured(bundle factBundle) CheckItem {
	// title 是该项的固定中文名称，两种结论共用同一标题。
	title := "AI 文本模型参数已配置"
	if bundle.aiConfigErr != nil {
		return checkItem(CheckAITextConfigured, title, GroupAI, StatusFail, readFailureDetail("AI 配置"), "", true)
	}
	// missing 依次记录缺失的配置项中文名称，只写类别名不写任何取值。
	missing := make([]string, 0, 3)
	if !bundle.aiConfig.TextEndpointConfigured {
		missing = append(missing, "服务地址")
	}
	if !bundle.aiConfig.TextModelConfigured {
		missing = append(missing, "模型名称")
	}
	if !bundle.aiConfig.TextKeyConfigured {
		missing = append(missing, "访问密钥")
	}
	if len(missing) > 0 {
		return checkItem(CheckAITextConfigured, title, GroupAI, StatusFail, "AI 文本模型连接参数不完整，缺少："+strings.Join(missing, "、"), "", true)
	}
	return checkItem(CheckAITextConfigured, title, GroupAI, StatusPass, "AI 文本模型的服务地址、模型名称与访问密钥均已配置", "", true)
}

// checkAITextConnectivity 给出 AI 文本模型连通性检查项的快照占位结论。
// 该项必须真实调用一次文本模型并消耗 token，因此快照读取永远不代为执行，结论恒为 not_run。
// 返回值是带动作键的 not_run 结论，使用者点击深度检测后才会真实执行。
func checkAITextConnectivity() CheckItem {
	return checkItem(CheckAITextConnectivity, "AI 文本模型连通性", GroupAI, StatusNotRun, "该项会消耗 AI token，快照不会代为执行；点击深度检测后才会真实调用一次文本模型", ActionAITextPing, true)
}

// checkAIVisionConfigured 评估 AI 视觉模型名称是否已配置。
// 视觉模型没有独立的连通性入口，因此快照只核查是否已配置，不发任何请求。
// bundle 是已读取的本地事实包；返回值是「AI 视觉模型已配置」结论，未配置时只提示隐患不阻塞开卖。
func checkAIVisionConfigured(bundle factBundle) CheckItem {
	// title 是该项的固定中文名称，三种结论共用同一标题。
	title := "AI 视觉模型已配置"
	if bundle.aiConfigErr != nil {
		return checkItem(CheckAIVisionConfigured, title, GroupAI, StatusFail, readFailureDetail("AI 配置"), "", false)
	}
	if !bundle.aiConfig.VisionModelConfigured {
		return checkItem(CheckAIVisionConfigured, title, GroupAI, StatusWarn, "尚未配置 AI 视觉模型名称，图片类消息将无法走视觉识别", "", false)
	}
	return checkItem(CheckAIVisionConfigured, title, GroupAI, StatusPass, "AI 视觉模型名称已配置", "", false)
}

// checkAIVisionConnectivity 给出 AI 视觉模型连通性检查项的快照占位结论。
// 该项必须真实调用一次视觉模型并消耗 token，因此快照读取永远不代为执行，结论恒为 not_run。
// 返回值是带动作键的 not_run 结论，使用者点击深度检测后才会真实执行。
func checkAIVisionConnectivity() CheckItem {
	return checkItem(CheckAIVisionConnectivity, "AI 视觉模型连通性", GroupAI, StatusNotRun, "该项会消耗 AI token，快照不会代为执行；点击深度检测后才会真实调用一次视觉模型", ActionAIVisionPing, false)
}
