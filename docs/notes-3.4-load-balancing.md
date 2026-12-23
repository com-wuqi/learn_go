# 3.4 负载均衡学习笔记

> 入口：先复盘 3.3-E 的客户端链路，再按“契约 → 验收测试 → TODO 骨架 → 实现 → race”
> 推进。本文记录 3.4-A 结论，并定义当前阶段 3.4-B。

## 1. 前置复盘：3.3-E 客户端链路

```text
应用
  └─ NewEtcdServiceConn(ctx, cli, service)
       ├─ 校验 service 是非空裸服务名
       ├─ target = etcd:///<service>
       ├─ 注册 EtcdResolverBuilder、insecure、默认 round_robin
       └─ 返回惰性的 grpc.ClientConn

ClientConn 建立连接时
  └─ EtcdResolverBuilder.Build
       ├─ ResolverServiceName(target)
       ├─ NewServiceDiscovery：Get 全量快照 @ revision R
       ├─ Subscribe：拿到独立实例副本 + Updates 信号
       ├─ 同步 UpdateState(完整地址列表)
       └─ 后台循环：Updates → 重读完整实例表 → UpdateState
                     Errors  → ClientConn.ReportError

gRPC ClientConn
  └─ round_robin 只在当前 READY 的子连接之间分发 RPC

副本 Stop
  └─ 注销 etcd key / Revoke lease
       → ServiceDiscovery Watch 到 DELETE
       → resolver UpdateState(去掉下线地址的新完整列表)
       → round_robin 后续不再选择该副本

ClientConn.Close
  └─ resolver.Close
       → subscription.Cancel
       → discovery.Close
       → 等待 resolver 后台退出
       （不关闭应用共享的 etcd client）
```

复盘要点：

- `Updates` 只是“状态可能变了”的合并信号，不携带增量；resolver 每次都从 discovery 读取完整快照。
- `ClientConn.UpdateState` 收到的是完整地址列表，轮询器必须支持整体替换，而不是逐条 add/remove。
- 3.3 的地址选择和 READY 判定由 gRPC 内置 `round_robin` 完成；测试验证的是分发结果和下线切换。
- `WaitForReady` 只决定暂时没有 READY 连接时 RPC 是否等待，不等于自动重试已经执行失败的一次 RPC。
- `NewEtcdServiceConn` 不拥有 etcd client；`ClientConn.Close` 会结束它自己的 resolver。

## 2. 3.4 目标与阶段

3.3 已经验证了“发现驱动的 gRPC round_robin”。3.4 要进一步显式实现并验证负载均衡器自己的状态：

- **3.4-A：并发安全的 round_robin 核心**（✅ 2026-12-23 验收通过）
    - 完整快照校验、稳定顺序、原子替换、并发游标、快照所有权
    - 练习：`practice/load_balancer.go`
    - 验收：`practice/load_balancer_test.go`
- **3.4-B：最少进行中请求 + lease 生命周期**（当前）
    - 每次选择增加 in-flight；完成时 Release 恰好一次；比较最少负载；处理并列
    - 练习：`practice/least_in_flight.go`
    - 验收：`practice/least_in_flight_test.go`
- **3.4-C：故障隔离与恢复**
    - 连接/调用失败后临时摘除，冷却时间后放行探测，成功恢复
    - 区分后端列表变化与健康状态变化
- **3.4-D：接入 gRPC 客户端**
    - 将自定义节点选择接入 resolver/balancer/picker 链路
    - 用真实 RPC 验证分发、摘除和恢复

每阶段只增加一个核心不变量，等前一阶段通过测试和设计复盘后再继续。

## 3. 3.4-A 契约：`RoundRobinBalancer`（已验收）

### 3.4-A.1 快照校验

- `nil` 或空切片是合法快照，表示当前无后端；构造成功，`Next` 返回 `ErrNoBackends`。
- 每个地址必须是非空字符串，且首尾不能有空白。
- 地址必须唯一；重复地址直接报错，避免某个后端被静默加权。
- 保留调用方给定的地址顺序。
- 无效的构造参数返回 `(nil, error)`。

### 3.4-A.2 选择语义

- 第一次成功 `Next` 返回下标 0，随后按 `0, 1, ..., n-1, 0, ...` 循环。
- 快照为空时返回 `ErrNoBackends`，不能推进游标。
- `Next` 必须原子完成“读取快照 + 推进游标”。
- 固定快照下，多个 goroutine 并发调用 `Next` 的总分布必须精确均衡。

### 3.4-A.3 更新语义

- `Update` 接收完整新快照，不是增量 add/remove。
- 更新前校验整个快照；任一地址非法时，原快照和原游标都保持不变。
- 更新成功后，下一次 `Next` 从新快照下标 0 开始。
- 空快照是合法更新，后续 `Next` 返回 `ErrNoBackends`。
- `Update` 与 `Next` 并发调用必须安全；`Next` 只能看到完整旧快照或完整新快照。

### 3.4-A.4 所有权

- 构造和 `Update` 都会复制地址列表；返回后调用方修改原切片不能影响均衡器。
- `RoundRobinBalancer` 不负责关闭网络连接或 etcd client。

### 3.4-A.5 验收命令

```bash
go test ./practice -run TestRoundRobinBalancer -v -count=1
GOCACHE=/tmp/learngo-build-cache go test -race ./practice -run TestRoundRobinBalancer -v -count=1
go build ./...
```

验收结果：普通测试、race、20 次并发重复测试、`go build ./...` 与全仓库测试均通过。

关键结论：

- `Next` 在锁内一次性完成“读取当前快照 + 选择 + 推进游标”，并发下不会跳过或重复游标位置。
- `Update` 在修改状态前校验完整快照；失败时旧快照与旧游标都不受影响。
- 成功更新重置下标 0；空快照是合法状态，由 `Next` 返回 `ErrNoBackends`。
- 构造和更新都复制输入切片，所有权归 balancer 自己。

## 4. 3.4-B 契约：`LeastInFlightBalancer` + `BackendLease`

### 4.1 快照与选择

- 快照校验和所有权规则与 3.4-A 完全一致，空快照允许存在。
- `Acquire` 只在当前快照中选择，比较各地址当前未释放的 lease 数量。
- 选择最小值；多个地址并列时，选择当前快照中靠前的地址。
- “比较计数 → 选择 → 把该地址计数加一”必须在同一个并发临界区完成。
- 空快照返回 `(nil, ErrNoBackends)`，不修改任何计数。

### 4.2 Lease 生命周期

- 每次成功 `Acquire` 返回一个 `BackendLease`，调用方拥有它并最终调用 `Release`。
- `Backend()` 永远返回 Acquire 当时选中的地址，不受后续快照变化影响。
- `Release` 必须幂等且并发安全；同一个 lease 无论调用多少次，都只把计数减一。
- `Release` 不要求地址仍在当前快照中，也不能影响其他地址的计数。
- `InFlight(addr)` 返回读取瞬间该地址未释放的 lease 数；未知地址返回 0。

### 4.3 Update 与 in-flight 的关系

- `Update` 只替换“哪些地址可选”，不会自动释放已有 lease。
- 非法更新不能改变快照，也不能改变任何 in-flight 计数。
- 地址被移出快照后，它的未释放 lease 仍保留计数；之后再次加入时继续使用该计数。
- 因此“已知地址的计数”比“当前可选地址列表”生命周期更长，二者不能共用同一个清理条件。

### 4.4 验收命令

```bash
go test ./practice -run 'Test(LeastInFlightBalancer|BackendLease)' -v -count=1
GOCACHE=/tmp/learngo-build-cache go test -race ./practice -run 'Test(LeastInFlightBalancer|BackendLease)' -v -count=1
go build ./...
```

当前处于 3.4-B 的 TDD 红灯阶段：契约和验收测试已固定，实现 TODO 待完成。
