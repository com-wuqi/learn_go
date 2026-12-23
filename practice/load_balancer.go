package practice

import (
	"errors"
	"fmt"
	"strings"
	"sync"
)

// ============================================================
// 第三阶段 3.4-A：并发安全的 round_robin 负载均衡核心
//
// 3.3 已经通过 gRPC 内置的 round_robin 完成多副本调用。
// 3.4 不再依赖黑盒，自己维护“后端快照 + 选择游标”：
//   - 什么是一份合法快照
//   - 更新快照时如何保证原子性
//   - 多个 goroutine 同时选择时如何保持均衡且无 data race
// ============================================================

// ErrNoBackends 表示当前没有可用于选择的负载均衡后端。
var ErrNoBackends = errors.New("load balancer has no backends")

// RoundRobinBalancer 在完整后端地址快照之间轮询。
//
// 并发契约：
//   - New/RoundRobinBalancer、Next、Update 可被多个 goroutine 并发调用
//   - Next 必须原子地完成“读取快照 + 推进游标”，不能因竞争丢失一次轮询
//   - 构造和更新后各自拥有一份地址切片，不引用调用方传入的切片
type RoundRobinBalancer struct {
	// TODO: 设计并发安全状态。
	adders []string
	lock   sync.Mutex
	index  int
}

// NewRoundRobinBalancer 创建轮询负载均衡器。
//
// 契约：
//   - addrs 为空或 nil 时允许创建；之后 Next 返回 ErrNoBackends
//   - 每个地址必须是非空字符串，且首尾不能有空白
//   - 地址必须唯一；重复地址返回 error，避免某一后端被静默加权
//   - 保留调用方传入的地址顺序
//   - 参数无效时返回 (nil, error)
//   - 返回对象不持有 addrs 引用的底层数组
func NewRoundRobinBalancer(addrs []string) (*RoundRobinBalancer, error) {
	// TODO
	set := make(map[string]struct{}, len(addrs))
	rbb := &RoundRobinBalancer{
		adders: make([]string, 0),
		lock:   sync.Mutex{},
		index:  0,
	}
	for _, addr := range addrs {
		if addr == "" || strings.TrimSpace(addr) != addr {
			return nil, fmt.Errorf("invalid address: %s", addr)
		}
		if _, ok := set[addr]; ok {
			return nil, fmt.Errorf("duplicate address: %s", addr)
		}
		set[addr] = struct{}{}
		rbb.adders = append(rbb.adders, addr)
	}
	return rbb, nil
}

// Next 从当前快照中选择下一个后端。
//
// 契约：
//   - 第一次成功选择返回快照中的下标 0
//   - 后续成功选择依次循环：0, 1, ..., n-1, 0, ...
//   - 当前快照为空时返回 ErrNoBackends，不推进游标
//   - 并发调用时不跳过、不重复同一次游标位置，并整体保持均匀
func (b *RoundRobinBalancer) Next() (string, error) {
	// TODO
	b.lock.Lock()
	defer b.lock.Unlock()
	if len(b.adders) == 0 {
		return "", ErrNoBackends
	}
	now := b.adders[b.index]
	b.index = (b.index + 1) % len(b.adders)
	return now, nil
}

// Update 用一份完整的新快照原子替换当前后端列表。
//
// 契约：
//   - 校验规则与 NewRoundRobinBalancer 相同
//   - nil 或空切片是合法更新；替换后 Next 返回 ErrNoBackends
//   - 参数无效时返回 error，原快照和原游标都必须保持不变
//   - 更新成功后从新快照下标 0 开始轮询
//   - 新快照由 balancer 自己持有，不引用调用方的切片
//   - 与 Next 并发调用时必须安全；每次 Next 看到的是完整旧快照或完整新快照
func (b *RoundRobinBalancer) Update(addrs []string) error {
	// TODO
	b.lock.Lock()
	defer b.lock.Unlock()
	newAdders := make([]string, 0)
	set := make(map[string]struct{}, len(addrs))
	for _, addr := range addrs {
		if addr == "" || strings.TrimSpace(addr) != addr {
			return fmt.Errorf("invalid address: %s", addr)
		}
		if _, ok := set[addr]; ok {
			return fmt.Errorf("duplicate address: %s", addr)
		}
		set[addr] = struct{}{}
		newAdders = append(newAdders, addr)
	}
	b.adders = newAdders
	b.index = 0
	return nil
}

// 自检：
//   - 三个后端连续选择结果严格按调用方顺序循环
//   - nil/空快照返回 ErrNoBackends，不推进游标
//   - 非法新快照不会破坏旧快照或旧游标
//   - 成功更新后从下标 0 开始
//   - 调用方后续修改传入切片不会影响 balancer
//   - 并发 Next / Update 无 data race，固定快照下分布精确均衡
// ------------------------------------------------------------
