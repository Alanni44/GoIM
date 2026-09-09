package message

import (
	"context"

	imv1 "goim/api/proto/im/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

// DialMessageService connects a Gateway to the Message unary service.
func DialMessageService(ctx context.Context, address string) (*grpc.ClientConn, imv1.MessageServiceClient, error) {
	connection, err := grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, nil, err
	}
	return connection, imv1.NewMessageServiceClient(connection), nil
}
