package message

import (
	"context"
	imv1 "goim/api/proto/im/v1"
	"goim/internal/rpcsecurity"
	"google.golang.org/grpc"
)

// DialMessageService uses environment-configured mTLS. Explicit options allow
// callers such as isolated tests to supply their own transport configuration.
func DialMessageService(ctx context.Context, address string, options ...grpc.DialOption) (*grpc.ClientConn, imv1.MessageServiceClient, error) {
	if len(options) == 0 {
		cred, err := rpcsecurity.LoadEnvironment().ClientCredentials()
		if err != nil {
			return nil, nil, err
		}
		options = []grpc.DialOption{grpc.WithTransportCredentials(cred)}
	}
	connection, err := grpc.NewClient(address, options...)
	if err != nil {
		return nil, nil, err
	}
	return connection, imv1.NewMessageServiceClient(connection), nil
}
