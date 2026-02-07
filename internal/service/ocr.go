package service

import (
	"context"
	"fmt"
	"time"

	pb "github.com/salman/knowledge-base/proto/docreader"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

type DocReaderClient struct {
	client pb.DocReaderClient
	conn   *grpc.ClientConn
}

func NewDocReaderClient(addr string) (*DocReaderClient, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	conn, err := grpc.DialContext(ctx, addr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(100*1024*1024)), // 100MB
		grpc.WithDefaultCallOptions(grpc.MaxCallSendMsgSize(100*1024*1024)),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to docreader at %s: %w", addr, err)
	}

	return &DocReaderClient{
		client: pb.NewDocReaderClient(conn),
		conn:   conn,
	}, nil
}

func (c *DocReaderClient) Parse(ctx context.Context, fileContent []byte, fileName, fileType string, chunkSize, chunkOverlap int) ([]*pb.DocChunk, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	resp, err := c.client.ParseDocument(ctx, &pb.ParseRequest{
		FileContent:  fileContent,
		FileName:     fileName,
		FileType:     fileType,
		ChunkSize:    int32(chunkSize),
		ChunkOverlap: int32(chunkOverlap),
	})
	if err != nil {
		return nil, fmt.Errorf("docreader parse failed: %w", err)
	}

	if resp.Error != "" {
		return nil, fmt.Errorf("docreader error: %s", resp.Error)
	}

	return resp.Chunks, nil
}

func (c *DocReaderClient) Close() error {
	if c.conn != nil {
		return c.conn.Close()
	}
	return nil
}
