package practice

import (
	"fmt"
	"strings"
	"sync"
)

// ============================================================
// 第三阶段 3.4-B：最少进行中请求 + lease 生命周期
//
// round_robin 只关心“轮到谁”；least_in_flight 还要知道
// 每个后端当前有多少个尚未完成的请求。
//
// 一次成功的选择不只是一段字符串，而是一份 lease：
//   - Acquire：选择当前 in-flight 最少的后端，并把它加一
//   - 调用方执行请求
//   - Release：把对应后端的 in-flight 减一，且只能减一次
// ============================================================

// BackendLease 表示一次成功的后端选择。
//
// 契约：
//   - Backend 返回 Acquire 当时的地址，之后 Update 快照也不能改变它
//   - Release 幂等且并发安全：同一个 lease 被调用多次只减一次
//   - Release 不依赖该地址仍存在于当前快照中
//   - 调用方拥有 lease；每个成功 Acquire 的 lease 最终都必须 Release
type BackendLease struct {
	// TODO: 设计 lease 到 balancer / 后端的关联。
	addr    string
	release func()
	once    sync.Once
}

// Backend 返回本次选择的后端地址。
func (l *BackendLease) Backend() string {
	// TODO
	return l.addr
}

// Release 结束本次选择占用的进行中名额。
func (l *BackendLease) Release() {
	// TODO
	l.once.Do(
		l.release,
	)
}

// LeastInFlightBalancer 始终优先选择当前进行中请求最少的后端。
//
// 并发契约：
//   - NewLeastInFlightBalancer、Acquire、Update、InFlight 可并发调用
//   - Acquire 必须原子完成“比较计数 + 选择 + 计数加一”
//   - Release 必须原子完成“幂等检查 + 计数减一”，不能把计数减成负数
type LeastInFlightBalancer struct {
	// TODO: 设计并发安全状态。
	lock           sync.Mutex
	addrs          []string
	addrs2CountMap map[string]int
}

// NewLeastInFlightBalancer 创建最少进行中请求负载均衡器。
//
// 契约：
//   - addrs 为空或 nil 时允许创建；之后 Acquire 返回 ErrNoBackends
//   - 快照校验规则与 RoundRobinBalancer 相同：
//     地址非空、无首尾空白、不重复，并保留调用方顺序
//   - 参数无效时返回 (nil, error)
//   - 返回对象复制 addrs，不持有调用方切片的底层数组
func NewLeastInFlightBalancer(addrs []string) (*LeastInFlightBalancer, error) {
	// TODO
	set := make(map[string]struct{}, len(addrs))
	lifb := &LeastInFlightBalancer{
		addrs:          make([]string, 0),
		addrs2CountMap: make(map[string]int),
	}
	for _, addr := range addrs {
		if addr == "" || strings.TrimSpace(addr) != addr {
			return nil, fmt.Errorf("invalid address: %s", addr)
		}
		if _, ok := set[addr]; ok {
			return nil, fmt.Errorf("duplicate address: %s", addr)
		}
		set[addr] = struct{}{}
		lifb.addrs = append(lifb.addrs, addr)
		lifb.addrs2CountMap[addr] = 0
	}
	return lifb, nil
}

// Acquire 选择进行中请求最少的后端，并返回一份占用名额的 lease。
//
// 契约：
//   - 只考虑当前快照里的后端
//   - 选择 in-flight 最小的后端；并列时选择当前快照中靠前的地址
//   - 选定后必须先把该地址的 in-flight 加一，再返回 lease
//   - 当前快照为空时返回 (nil, ErrNoBackends)，不修改任何计数
//   - 并发 Acquire 不得丢失计数，固定快照、相同并发占用下应保持均衡
func (b *LeastInFlightBalancer) Acquire() (*BackendLease, error) {
	// TODO
	b.lock.Lock()
	defer b.lock.Unlock()
	if len(b.addrs) == 0 {
		return nil, ErrNoBackends
	}
	minAddr := b.addrs[0]
	minCount := b.addrs2CountMap[minAddr]
	for _, addr := range b.addrs {
		if b.addrs2CountMap[addr] < minCount {
			minAddr = addr
			minCount = b.addrs2CountMap[addr]
		}
	}
	b.addrs2CountMap[minAddr] += 1
	releaseFn := func() {
		b.lock.Lock()
		defer b.lock.Unlock()
		b.addrs2CountMap[minAddr] -= 1
	}
	return &BackendLease{
		addr:    minAddr,
		release: releaseFn,
		once:    sync.Once{},
	}, nil
}

// Update 用一份完整的新快照原子替换可选后端列表。
//
// 契约：
//   - 校验和所有权规则与 NewLeastInFlightBalancer 相同
//   - 参数无效时返回 error，原快照和所有 in-flight 计数保持不变
//   - nil 或空切片是合法更新；之后 Acquire 返回 ErrNoBackends
//   - Update 只改变“哪些地址可选”，不自动 Release 已有 lease
//   - 被移除地址的 in-flight 计数由已有 lease 继续持有，直到 Release
//   - 地址被移除后再加入时，尚未释放的 in-flight 计数仍必须保留
func (b *LeastInFlightBalancer) Update(addrs []string) error {
	// TODO
	b.lock.Lock()
	defer b.lock.Unlock()
	if addrs == nil || len(addrs) == 0 {
		b.addrs = nil // safe
		return nil
	}
	set := make(map[string]struct{}, len(addrs))
	newAddrs := make([]string, 0, len(addrs))
	for _, addr := range addrs[1:] {
		if addr == "" || strings.TrimSpace(addr) != addr {
			return fmt.Errorf("invalid address: %s", addr)
		}
		if _, ok := set[addr]; ok {
			return fmt.Errorf("duplicate address: %s", addr)
		}
		set[addr] = struct{}{}
		newAddrs = append(newAddrs, addr)
	}
	for _, addr := range newAddrs {
		// 先校验、后修改
		if _, ok := b.addrs2CountMap[addr]; !ok {
			b.addrs2CountMap[addr] = 0
		}
	}
	b.addrs = newAddrs
	return nil
}

// InFlight 返回指定地址当前尚未释放的 lease 数量。
//
// 契约：
//   - 未知地址或已全部释放的地址返回 0
//   - 地址即使暂时不在当前快照中，只要还有未释放 lease，也要返回真实计数
//   - 返回值是读取瞬间的一致快照，不返回内部可变结构
func (b *LeastInFlightBalancer) InFlight(addr string) int {
	// TODO
	b.lock.Lock()
	defer b.lock.Unlock()
	return b.addrs2CountMap[addr]
}

// 自检：
//   - 三个后端初始都为 0 时，依次选中下标 0、1、2
//   - 某后端持有 lease 时，下一次选择会避开它
//   - 计数并列时按当前快照顺序选择
//   - 同一个 lease 重复或并发 Release，计数只减一次
//   - 快照更新不重置已有 in-flight；地址移除后加入仍延续未释放计数
//   - 并发 Acquire / Release / Update / InFlight 无 data race
// ------------------------------------------------------------
