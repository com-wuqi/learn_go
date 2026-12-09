package practice

import (
	"context"
	"fmt"

	"go.etcd.io/etcd/client/v3"
	"google.golang.org/grpc"
)

// ============================================================
// 第三阶段 3.3-E3B：通过 etcd resolver 调用多副本 gRPC 服务
//
// 客户端不直接选择实例地址。它使用：
//   - E2 的 EtcdResolverBuilder 订阅 etcd 实例变化
//   - gRPC round_robin 在当前 READY 的副本之间分发 RPC
//
// 参考：review/grpc_resolver.go
// ============================================================

// NewEtcdServiceConn 创建由 etcd 服务发现驱动的 gRPC ClientConn。
//
// 契约：
//   - service 是裸服务名，非空且不包含 "/"
//   - target 为 etcd:///<service>
//   - 使用 grpc.WithResolvers(NewEtcdResolverBuilder(ctx, cli))
//   - 使用 insecure.NewCredentials()
//   - 默认 service config 选择 round_robin
//   - 不拥有 cli；返回的 ClientConn 由调用方关闭
//   - grpc.NewClient 是惰性的，连接错误通常在 RPC 时出现
func NewEtcdServiceConn(ctx context.Context, cli *clientv3.Client, service string) (*grpc.ClientConn, error) {
	// TODO

	return nil, fmt.Errorf("TODO: implement NewEtcdServiceConn")
}
