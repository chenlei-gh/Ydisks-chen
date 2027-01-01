package engine

import (
	"strings"
	"sync"
	"time"
)

// recentSelfSentRetention 限制本进程出站文本在近期发送表中的保留时长。
// 窗口必须覆盖平台回显通常的到达延迟（秒级），同时避免长期运行账号无限增长内存。
const recentSelfSentRetention = 60 * time.Second

// maxRecentSelfSentEntries 限制单账号近期发送表的条目上限；超过后淘汰最早的记录。
const maxRecentSelfSentEntries = 512

// selfSentKey 是近期发送表的索引键：同一会话中相同正文的回显才会命中。
type selfSentKey struct {
	// chatID 是已去除闲鱼协议后缀的会话标识。
	chatID string
	// text 是去除首尾空白后的出站正文。
	text string
}

// selfSentRecord 保存一条本进程出站记录的来源分类和登记时间。
type selfSentRecord struct {
	// origin 是登记时的来源分类：local 或 automation。
	origin string
	// at 是登记时间，用于过期淘汰。
	at time.Time
	// token 是本条记录在登记表内的唯一序号，供发送失败时精确撤销，不误删并发同文发送的记录。
	token uint64
}

// recentSelfSentRegistry 登记本进程刚刚发出的出站文本，供 WebSocket 回显观察判定来源。
// 它由单个账号运行时拥有；mu 保护 entries、order 与 nextToken，锁内只做内存读写，不执行 I/O、日志或 Context 等待。
// 登记必须发生在 WebSocket 写入之前：平台回显可能在发送调用返回前到达，若登记滞后会被误判为外部人工消息。
// 本表与 echoTracker 互不替代：echoTracker 负责自动化回显确认，本表只负责来源分类。
type recentSelfSentRegistry struct {
	// mu 保护 entries、order 和 nextToken 的全部读写。
	mu sync.Mutex
	// entries 按会话和正文保存尚未过期的出站记录；切片保留同文的发送顺序。
	entries map[selfSentKey][]selfSentRecord
	// order 按登记顺序保存键，用于在超限时淘汰最早记录。
	order []selfSentKey
	// nextToken 是下一条登记记录的序号，单调递增且在单账号内唯一。
	nextToken uint64
}

// newRecentSelfSentRegistry 创建账号级本进程出站登记表。
func newRecentSelfSentRegistry() *recentSelfSentRegistry {
	return &recentSelfSentRegistry{entries: make(map[selfSentKey][]selfSentRecord)}
}

// record 登记一条本进程出站文本；chatID 和 text 构成匹配键，origin 是来源分类。
// 返回非零 token 供发送失败时调用 discard 精确撤销；键为空或登记表未初始化时返回 0 表示未登记。
// 重复登记同文会按顺序追加，保证多次发送后各条回显都能依次命中。
func (r *recentSelfSentRegistry) record(chatID, origin, text string) uint64 {
	if r == nil {
		return 0
	}
	// key 是归一化后的会话与正文索引。
	key := selfSentKey{chatID: normalizeOutgoingIdentity(chatID), text: strings.TrimSpace(text)}
	if key.chatID == "" || key.text == "" {
		return 0
	}
	// now 是本次登记时间，同时用于过期清理。
	now := time.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pruneLocked(now)
	r.nextToken++
	// token 是本条记录的唯一序号；回绕到零时跳过以保持“零值即未登记”的约定。
	token := r.nextToken
	if token == 0 {
		r.nextToken++
		token = r.nextToken
	}
	r.entries[key] = append(r.entries[key], selfSentRecord{origin: origin, at: now, token: token})
	if len(r.entries[key]) == 1 {
		r.order = append(r.order, key)
	}
	for len(r.order) > maxRecentSelfSentEntries {
		// oldest 是最早登记且仍存在的键；淘汰它以保持有界。
		oldest := r.order[0]
		delete(r.entries, oldest)
		r.order = r.order[1:]
	}
	return token
}

// discard 按 token 精确撤销一条尚未被回显消费的登记；仅用于发送失败或确认失败后回收幽灵记录。
// chatID 和 text 必须与登记时一致；token 为零或已被消费时不做任何事。
func (r *recentSelfSentRegistry) discard(chatID, text string, token uint64) {
	if r == nil || token == 0 {
		return
	}
	// key 是归一化后的会话与正文索引。
	key := selfSentKey{chatID: normalizeOutgoingIdentity(chatID), text: strings.TrimSpace(text)}
	if key.chatID == "" || key.text == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	// records 是当前键下尚未过期的记录。
	records := r.entries[key]
	// index 和 record 遍历当前键下尚未过期的记录，匹配到指定撤销令牌后移除。
	for index, record := range records {
		if record.token != token {
			continue
		}
		records = append(records[:index], records[index+1:]...)
		if len(records) == 0 {
			delete(r.entries, key)
			r.removeOrderLocked(key)
		} else {
			r.entries[key] = records
		}
		return
	}
}

// classify 判断一条回显是否对应本进程近期发送；命中时消费最早一条记录并返回其来源，否则返回 external。
// 消费而非只读是为了让同文多次发送后的多条回显能一一对应，避免一条回显被重复认领。
// 同一平台消息重复推送的场景由下游按平台消息键幂等拦截，不依赖本表重复命中。
func (r *recentSelfSentRegistry) classify(chatID, text string) string {
	if r == nil {
		return OutgoingOriginExternal
	}
	// key 是归一化后的会话与正文索引。
	key := selfSentKey{chatID: normalizeOutgoingIdentity(chatID), text: strings.TrimSpace(text)}
	if key.chatID == "" || key.text == "" {
		return OutgoingOriginExternal
	}
	// now 用于本次过期清理。
	now := time.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pruneLocked(now)
	// records 是当前键下尚未过期的记录。
	records := r.entries[key]
	if len(records) == 0 {
		return OutgoingOriginExternal
	}
	// origin 是最早一条记录的来源，消费后从切片移除。
	origin := records[0].origin
	records = records[1:]
	if len(records) == 0 {
		delete(r.entries, key)
		r.removeOrderLocked(key)
	} else {
		r.entries[key] = records
	}
	return origin
}

// removeOrderLocked 从顺序表中删除指定键；调用方必须持有 r.mu。
func (r *recentSelfSentRegistry) removeOrderLocked(key selfSentKey) {
	// index 遍历顺序表寻找目标键。
	for index, candidate := range r.order {
		if candidate == key {
			r.order = append(r.order[:index], r.order[index+1:]...)
			return
		}
	}
}

// pruneLocked 清理所有已过期的记录并同步顺序表；调用方必须持有 r.mu。
func (r *recentSelfSentRegistry) pruneLocked(now time.Time) {
	// key 遍历全部登记键；删除时不得在 range 中直接写 map，故先收集待删键。
	var expired []selfSentKey
	// key 和 records 遍历全部登记键与其记录切片，收集已过期的键统一清理。
	for key, records := range r.entries {
		// firstValid 是第一个仍在保留窗口内的记录下标。
		firstValid := 0
		for firstValid < len(records) && now.Sub(records[firstValid].at) >= recentSelfSentRetention {
			firstValid++
		}
		if firstValid == len(records) {
			expired = append(expired, key)
			continue
		}
		if firstValid > 0 {
			r.entries[key] = records[firstValid:]
		}
	}
	// key 表示当前待删除的过期键。
	for _, key := range expired {
		delete(r.entries, key)
		r.removeOrderLocked(key)
	}
}
