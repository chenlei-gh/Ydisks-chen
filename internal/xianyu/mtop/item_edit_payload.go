// 本文件实现闲鱼 PC 编辑页改价写载荷的构造：快照全量回填、排除清单、布尔归一与价格写入。
//
// 拆分原因：载荷构造是纯函数（无网络、无凭证、无客户端状态），与端点链路、签名重试职责不同，
// 放在同一文件会突破仓库 800 行生产文件门禁。
// 契约依据：docs/architecture/resale-roadmap.md §8.2.1（2026-12-26 实物类目在售单规格商品实测）。
package mtop

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// itemEditExcludedBackfillKeys 是不允许回填到 edit 载荷的 editDetail 字段名，值是中文排除原因。
//
// edit 是全量覆盖语义：漏回填的字段会被平台静默清空（图片、属性、发货信息），
// 因此默认回填快照中的全部字段、只排除下列字段；白名单回填在平台新增字段时必然遗漏。
var itemEditExcludedBackfillKeys = map[string]string{
	// redirectUrl 是编辑页跳转地址，属于运行时页面信息，不是商品属性。
	"redirectUrl": "编辑页跳转地址，非商品属性",
	// jumpUrl 与 redirectUrl 同类，同样不是商品属性。
	"jumpUrl": "编辑页跳转地址，非商品属性",
	// uniqueCode 必须每次提交按时刻重新生成，回填快照值会与平台幂等校验冲突。
	"uniqueCode": "每次提交必须重新生成",
}

// itemEditFeeBooleanKeys 是 itemPostFeeDTO 中必须归一为真 bool 的字段名；快照以字符串形态返回它们。
var itemEditFeeBooleanKeys = []string{"canFreeShipping", "supportFreight", "onlyTakeSelf"}

// itemEditCloneValue 通过 JSON 往返深拷贝一个值，避免回填时改动 editDetail 快照原文。
// 返回值依次为独立副本与拷贝失败原因；失败时不得返回半成品副本。
func itemEditCloneValue(value any) (any, error) {
	// raw、marshalErr 分别是序列化后的字节与序列化失败原因。
	raw, marshalErr := json.Marshal(value)
	if marshalErr != nil {
		return nil, marshalErr
	}
	// cloned 是反序列化得到的独立副本。
	var cloned any
	// unmarshalErr 是反序列化失败原因。
	if unmarshalErr := json.Unmarshal(raw, &cloned); unmarshalErr != nil {
		return nil, unmarshalErr
	}
	return cloned, nil
}

// itemEditBoolLike 把布尔或字符串形式的布尔值规范为 bool，其他类型原样返回。
// PC 编辑页提交时这些字段是真正的布尔值；原样回传字符串形态可能被平台拒绝或改变语义。
func itemEditBoolLike(value any) any {
	// typed 是类型归一后的字段值。
	switch typed := value.(type) {
	case bool:
		return typed
	case string:
		return strings.EqualFold(strings.TrimSpace(typed), "true")
	default:
		return value
	}
}

// itemEditLikeType 按原值的 JSON 类型写入价格文本：原值是字符串（实测形态）就写字符串，否则写整数。
// 平台对同一字段的类型要求只实测过 string，保留原类型最稳。
func itemEditLikeType(original any, text string) any {
	// isText 表示原值是否为字符串类型。
	if _, isText := original.(string); isText {
		return text
	}
	// number、convErr 是把文本转成整数的结果与转换失败原因；转换失败时退回字符串，交由平台判定。
	number, convErr := strconv.ParseInt(text, 10, 64)
	if convErr != nil {
		return text
	}
	return number
}

// itemEditNormalizeBooleans 把载荷中以字符串表示的布尔字段转为真正的布尔值，与 PC 编辑页提交一致。
// 其中 itemTextDTO.titleDescSeparate 必须保持布尔值：全量覆盖时若类型不对，已填标题可能被描述顶替。
func itemEditNormalizeBooleans(payload map[string]any) {
	// fee 是运费相关的字段值。
	if fee := mapFromAny(payload["itemPostFeeDTO"]); fee != nil {
		// key 是需要归一的运费布尔字段名。
		for _, key := range itemEditFeeBooleanKeys {
			// value、exists 是该字段的原值与存在标记；缺失时不凭空补值。
			if value, exists := fee[key]; exists {
				fee[key] = itemEditBoolLike(value)
			}
		}
	}
	// text 是标题描述节点。
	if text := mapFromAny(payload["itemTextDTO"]); text != nil {
		// value、exists 是平台返回的分离标志及其存在标记；缺失时不凭空补值。
		if value, exists := text["titleDescSeparate"]; exists {
			text["titleDescSeparate"] = itemEditBoolLike(value)
		}
	}
	// protocols、isList 分别是服务承诺列表与其类型断言成功标记。
	protocols, isList := payload["userRightsProtocols"].([]any)
	if !isList {
		return
	}
	// protocol 是当前服务承诺项。
	for _, protocol := range protocols {
		// fields 是该承诺项的对象形式。
		if fields := mapFromAny(protocol); fields != nil {
			// value、exists 是该承诺项的启用标志及其存在标记。
			if value, exists := fields["enable"]; exists {
				fields["enable"] = itemEditBoolLike(value)
			}
		}
	}
}

// itemEditBuildPayload 以 editDetail 快照为底生成全量覆盖载荷，只改价格字段。
//
// 快照字段先经 JSON 往返深拷贝，绝不改动快照原文；随后写入 itemId、sourceId（实测必须取 itemId）、
// 按提交时刻重新生成的 uniqueCode、固定的 bizcode 与 publishScene，并在 itemTypeStr 缺失时补实测取值。
// 返回值依次为载荷与失败原因；快照缺少价格节点或价格字段、目标价非法时拒绝构造，不凭空补值。
func itemEditBuildPayload(snapshot map[string]any, itemID string, newPriceCents int64) (map[string]any, error) {
	// target 是本次要写入的价格文本，单位为分；它同时用于保留快照原类型。
	target := strconv.FormatInt(newPriceCents, 10)
	// parsed、parseErr 是把目标价格文本转回整数的结果与转换失败原因；非法目标价必须在写请求之前被拒绝。
	parsed, parseErr := strconv.ParseInt(target, 10, 64)
	if parseErr != nil || parsed <= 0 {
		return nil, fmt.Errorf("目标售价 %q 必须是不小于 1 的整数（单位：分）", target)
	}
	// payload 是回填后的写载荷。
	payload := make(map[string]any, len(snapshot)+4)
	// name、value 遍历快照中的字段名与原值。
	for name, value := range snapshot {
		// reason 是该字段被排除回填的原因；非空表示本字段不得进入写载荷。
		if reason := itemEditExcludedBackfillKeys[name]; reason != "" {
			continue
		}
		// cloned、cloneErr 分别是深拷贝后的字段值与拷贝失败原因。
		cloned, cloneErr := itemEditCloneValue(value)
		if cloneErr != nil {
			return nil, fmt.Errorf("深拷贝编辑详情字段 %s 失败: %w", name, cloneErr)
		}
		payload[name] = cloned
	}
	payload["itemId"] = itemID
	// sourceId 必须取 itemId：2026-12-26 实测该取值生效，pcMainPublish 未实测。
	payload["sourceId"] = itemID
	// uniqueCode 是每次提交的唯一标识，必须按提交时刻重新生成。
	payload["uniqueCode"] = strconv.FormatInt(time.Now().UnixMicro(), 10)
	payload["bizcode"] = itemEditBizCode
	payload["publishScene"] = itemEditBizCode
	// exists 表示载荷是否已带 itemTypeStr；快照已给出时保留平台取值，只有缺失才补实测取值。
	if _, exists := payload["itemTypeStr"]; !exists {
		payload["itemTypeStr"] = itemEditPhysicalItemTypeStr
	}
	itemEditNormalizeBooleans(payload)
	// price 是载荷里的价格节点；缺失说明该商品无法安全改价。
	price := mapFromAny(payload["itemPriceDTO"])
	if price == nil {
		return nil, errors.New("快照未返回 itemPriceDTO，无法构造改价载荷")
	}
	// original、exists 分别是平台返回的当前售价原文与存在标记。
	original, exists := price["priceInCent"]
	if !exists {
		return nil, errors.New("快照的 itemPriceDTO 缺少 priceInCent，无法确认改价基线")
	}
	price["priceInCent"] = itemEditLikeType(original, target)
	return payload, nil
}
