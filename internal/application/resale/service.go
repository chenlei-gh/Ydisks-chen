package resale

// ServiceSet 把采购台账与底价查询组合为单一应用入口，供传输层通过一个消费者端口使用。
// 两个服务的方法名互不冲突，嵌入后各自的依赖保持独立。
type ServiceSet struct {
	*Service
	*FloorLookupService
}

// NewServiceSet 组合已构造完成的两个服务。
func NewServiceSet(ledger *Service, floors *FloorLookupService) *ServiceSet {
	return &ServiceSet{Service: ledger, FloorLookupService: floors}
}
