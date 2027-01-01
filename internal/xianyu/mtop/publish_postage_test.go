package mtop

import "testing"

// TestPostageDTOVirtualDefaultsToNoShipping 验证虚拟商品未显式指定邮费模式时按无需邮寄提交，实物与显式包邮保持原行为。
func TestPostageDTOVirtualDefaultsToNoShipping(t *testing.T) {
	// virtualDefault 是未填邮费模式的虚拟商品请求转换结果。
	virtualDefault := postageDTO(PublishItemRequest{Virtual: true, PostageMode: ""})
	if virtualDefault["canFreeShipping"] != false || virtualDefault["supportFreight"] != false || virtualDefault["templateId"] != "0" {
		t.Fatalf("虚拟商品留空邮费模式应按无需邮寄提交，实际=%v", virtualDefault)
	}
	// virtualExplicitFree 是显式选择包邮的虚拟商品请求转换结果。
	virtualExplicitFree := postageDTO(PublishItemRequest{Virtual: true, PostageMode: "free"})
	if virtualExplicitFree["canFreeShipping"] != true || virtualExplicitFree["supportFreight"] != true {
		t.Fatalf("虚拟商品显式指定 free 时应保留包邮参数，实际=%v", virtualExplicitFree)
	}
	// physicalDefault 是未填邮费模式的实物商品请求转换结果。
	physicalDefault := postageDTO(PublishItemRequest{Virtual: false, PostageMode: ""})
	if physicalDefault["canFreeShipping"] != true || physicalDefault["supportFreight"] != true {
		t.Fatalf("实物商品留空邮费模式应保持原有包邮默认行为，实际=%v", physicalDefault)
	}
}
