package adapter

// WithResaleAIBudgetGate 为选品解析器装配用户级预算闸门；nil 接收者原样返回，支持组合根的可选降级装配。
func (p *ResaleAIParser) WithResaleAIBudgetGate(gate *ResaleAIBudgetGate) *ResaleAIParser {
	if p == nil {
		return p
	}
	p.budgetGate = gate
	return p
}

// WithResaleAIBudgetGate 为上架写稿器装配用户级预算闸门；nil 接收者原样返回，支持组合根的可选降级装配。
func (w *ResaleAIDraftWriter) WithResaleAIBudgetGate(gate *ResaleAIBudgetGate) *ResaleAIDraftWriter {
	if w == nil {
		return w
	}
	w.budgetGate = gate
	return w
}

// WithResaleAIBudgetGate 为视觉选品与验货预填解析器装配用户级预算闸门；nil 接收者原样返回。
func (p *ResaleAIVisionParser) WithResaleAIBudgetGate(gate *ResaleAIBudgetGate) *ResaleAIVisionParser {
	if p == nil {
		return p
	}
	p.budgetGate = gate
	return p
}

// WithResaleAIBudgetGate 为面单 OCR 解析器装配用户级预算闸门；nil 接收者原样返回。
func (p *ResaleAIOcrParser) WithResaleAIBudgetGate(gate *ResaleAIBudgetGate) *ResaleAIOcrParser {
	if p == nil {
		return p
	}
	p.budgetGate = gate
	return p
}

// WithResaleAIBudgetGate 为行情样本去噪解析器装配用户级预算闸门；nil 接收者原样返回。
func (p *ResaleAIDenoiseParser) WithResaleAIBudgetGate(gate *ResaleAIBudgetGate) *ResaleAIDenoiseParser {
	if p == nil {
		return p
	}
	p.budgetGate = gate
	return p
}

// WithResaleAIBudgetGate 为滞销参谋文本模型装配用户级预算闸门；nil 接收者原样返回。
func (a *ResaleStaleTextAI) WithResaleAIBudgetGate(gate *ResaleAIBudgetGate) *ResaleStaleTextAI {
	if a == nil {
		return a
	}
	a.budgetGate = gate
	return a
}

// WithResaleAIBudgetGate 把用户级预算闸门装配到简报点评复用的文本调用器；nil 接收者或内部调用器均安全跳过。
func (a *ResaleBriefTextAI) WithResaleAIBudgetGate(gate *ResaleAIBudgetGate) *ResaleBriefTextAI {
	if a == nil || a.inner == nil {
		return a
	}
	a.inner.WithResaleAIBudgetGate(gate)
	return a
}
