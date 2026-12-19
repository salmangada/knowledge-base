package service

import (
	"context"
	"fmt"
	"sync"
	"time"

	pb "github.com/salman/knowledge-base/proto/docreader"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
)

// defaultParseTimeout applies when no positive timeout is configured.
const defaultParseTimeout = 30 * time.Minute

type DocReaderClient struct {
	addr         string
	parseTimeout time.Duration
	mu           sync.Mutex
	client       pb.DocReaderClient
	conn         *grpc.ClientConn
}

// NewDocReaderClient returns a lazily-connected client. The connection is
// established on first use so the application can start before DocReader is
// ready and still recover once it comes up.
// parseTimeout caps one ParseDocument call; zero or less means the default.
func NewDocReaderClient(addr string, parseTimeout time.Duration) *DocReaderClient {
	if parseTimeout <= 0 {
		parseTimeout = defaultParseTimeout
	}
	return &DocReaderClient{addr: addr, parseTimeout: parseTimeout}
}

func (c *DocReaderClient) connect(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.client != nil {
		return nil
	}

	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	conn, err := grpc.DialContext(ctx, c.addr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(100*1024*1024)), // 100MB
		grpc.WithDefaultCallOptions(grpc.MaxCallSendMsgSize(100*1024*1024)),
	)
	if err != nil {
		return fmt.Errorf("failed to connect to docreader at %s: %w", c.addr, err)
	}

	c.conn = conn
	c.client = pb.NewDocReaderClient(conn)
	return nil
}

func (c *DocReaderClient) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.conn != nil {
		_ = c.conn.Close()
	}
	c.conn = nil
	c.client = nil
}

func (c *DocReaderClient) Parse(ctx context.Context, fileContent []byte, fileName, fileType string, chunkSize, chunkOverlap int) ([]*pb.DocChunk, error) {
	ctx, cancel := context.WithTimeout(ctx, c.parseTimeout)
	defer cancel()

	const maxAttempts = 3
	var lastErr error

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if c.client == nil {
			if err := c.connect(ctx); err != nil {
				lastErr = err
				if attempt < maxAttempts {
					time.Sleep(time.Duration(attempt) * time.Second)
				}
				continue
			}
		}

		resp, err := c.client.ParseDocument(ctx, &pb.ParseRequest{
			FileContent:  fileContent,
			FileName:     fileName,
			FileType:     fileType,
			ChunkSize:    int32(chunkSize),
			ChunkOverlap: int32(chunkOverlap),
		})
		if err == nil {
			if resp.Error != "" {
				return nil, fmt.Errorf("docreader error: %s", resp.Error)
			}
			return resp.Chunks, nil
		}

		lastErr = err
		code := status.Code(err)
		if code == codes.DeadlineExceeded {
			// The whole time budget is spent: resending the file would only
			// make DocReader parse it again for nothing.
			return nil, fmt.Errorf("docreader parse timed out after %s (raise DOCREADER_TIMEOUT_MINUTES for very large documents): %w", c.parseTimeout, err)
		}
		if code == codes.Unavailable {
			c.reset()
			if attempt < maxAttempts {
				time.Sleep(time.Duration(attempt) * time.Second)
				continue
			}
		}
		return nil, fmt.Errorf("docreader parse failed: %w", err)
	}

	return nil, fmt.Errorf("docreader parse failed after %d attempts: %w", maxAttempts, lastErr)
}

func (c *DocReaderClient) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.conn != nil {
		return c.conn.Close()
	}
	return nil
}
