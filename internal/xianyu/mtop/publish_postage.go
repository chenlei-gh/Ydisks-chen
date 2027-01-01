package mtop

import "strconv"

// postageDTO 将发布请求的邮费模式转换为闲鱼发布协议字段；虚拟商品未显式指定邮费模式时按无需邮寄提交。
// req 是包含商品虚实属性、邮费模式与邮费分值的发布请求；返回值直接用于组装平台邮费对象。
func postageDTO(req PublishItemRequest) map[string]any {
	// out 保存待提交的平台邮费协议字段映射。
	out := map[string]any{"canFreeShipping": false, "supportFreight": false, "onlyTakeSelf": false}
	// mode 是生效后的邮费模式；虚拟商品留空时不得回退为包邮，避免平台按物流配送要求收货地址。
	mode := req.PostageMode
	if mode == "" && req.Virtual {
		mode = "none"
	}
	switch mode {
	case "free", "":
		out["canFreeShipping"] = true
		out["supportFreight"] = true
	case "distance":
		out["supportFreight"] = true
		out["templateId"] = "-100"
	case "fixed":
		out["supportFreight"] = true
		out["postPriceInCent"] = strconv.FormatInt(req.PostageCents, 10)
		out["templateId"] = "0"
	case "none":
		out["templateId"] = "0"
	default:
		out["canFreeShipping"] = true
		out["supportFreight"] = true
	}
	return out
}
