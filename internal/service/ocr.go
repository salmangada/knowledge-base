package service

import (
	"context"
	"errors"
	"fmt"
	"io"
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

// uploadPieceSize is how many file bytes go in one stream message.
const uploadPieceSize = 1 << 20

// DocReaderError is a failed parse with DocReader's gRPC status code.
type DocReaderError struct {
	Code codes.Code
	Msg  string
}

func (e *DocReaderError) Error() string {
	if e.Code == codes.DeadlineExceeded {
		return "docreader parse timed out (raise DOCREADER_TIMEOUT_MINUTES for very large documents)"
	}
	return fmt.Sprintf("docreader: %s", e.Msg)
}

// Permanent reports whether retrying the same file cannot help: the type is
// unsupported, the file has no text, or parsing ran out of time.
func (e *DocReaderError) Permanent() bool {
	switch e.Code {
	case codes.InvalidArgument, codes.FailedPrecondition, codes.DeadlineExceeded:
		return true
	}
	return false
}

// ParseStream sends the file read from r (size bytes) to DocReader in pieces
// and hands each batch of chunks to onBatch, in document order, as it
// arrives. It returns the total DocReader reported in its final message; the
// caller must compare it with the chunks it received. A stream that ends
// without that final message is an error, never a short result.
//
// Failures from DocReader are *DocReaderError. The call is not retried here:
// the file reader cannot be rewound, and the ingest queue retries the stage.
func (c *DocReaderClient) ParseStream(ctx context.Context, r io.Reader, size int64, fileName, fileType string,
	chunkSize, chunkOverlap int, onBatch func([]*pb.DocChunk) error) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, c.parseTimeout)
	defer cancel()

	client, err := c.ensureClient(ctx)
	if err != nil {
		return 0, &DocReaderError{Code: codes.Unavailable, Msg: err.Error()}
	}
	stream, err := client.ParseDocumentStream(ctx)
	if err != nil {
		return 0, c.rpcError(err)
	}

	if err := c.upload(stream, r, size, fileName, fileType, chunkSize, chunkOverlap); err != nil {
		return 0, err
	}

	total := -1
	for {
		resp, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return 0, c.rpcError(err)
		}
		switch p := resp.Payload.(type) {
		case *pb.ParseStreamResponse_Batch:
			if total >= 0 {
				return 0, &DocReaderError{Code: codes.Internal, Msg: "chunks sent after the final message"}
			}
			if err := onBatch(p.Batch.GetChunks()); err != nil {
				return 0, err
			}
		case *pb.ParseStreamResponse_Done:
			total = int(p.Done.GetTotalChunks())
		}
	}
	if total < 0 {
		return 0, &DocReaderError{Code: codes.DataLoss, Msg: "stream ended before parsing finished"}
	}
	return total, nil
}

// upload sends the header and the file, then closes the sending side. When
// DocReader ends the call early, Send returns io.EOF and the real status is
// read from Recv, so the reason is not lost.
func (c *DocReaderClient) upload(stream pb.DocReader_ParseDocumentStreamClient, r io.Reader, size int64,
	fileName, fileType string, chunkSize, chunkOverlap int) error {
	err := stream.Send(&pb.ParseStreamRequest{Payload: &pb.ParseStreamRequest_Header{Header: &pb.ParseHeader{
		FileName:     fileName,
		FileType:     fileType,
		ChunkSize:    int32(chunkSize),
		ChunkOverlap: int32(chunkOverlap),
		FileSize:     size,
	}}})
	buf := make([]byte, uploadPieceSize)
	for err == nil {
		n, rerr := io.ReadFull(r, buf)
		if n > 0 {
			err = stream.Send(&pb.ParseStreamRequest{Payload: &pb.ParseStreamRequest_Data{Data: buf[:n]}})
		}
		if errors.Is(rerr, io.EOF) || errors.Is(rerr, io.ErrUnexpectedEOF) {
			break
		}
		if rerr != nil {
			_ = stream.CloseSend()
			return fmt.Errorf("read file: %w", rerr)
		}
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return c.rpcError(err)
	}
	if err := stream.CloseSend(); err != nil {
		return c.rpcError(err)
	}
	return nil
}

func (c *DocReaderClient) ensureClient(ctx context.Context) (pb.DocReaderClient, error) {
	if err := c.connect(ctx); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.client == nil {
		return nil, fmt.Errorf("docreader at %s is not connected", c.addr)
	}
	return c.client, nil
}

// rpcError converts a gRPC failure into a *DocReaderError, dropping the
// connection when DocReader is unreachable so the next call dials again.
func (c *DocReaderClient) rpcError(err error) error {
	st, _ := status.FromError(err)
	if st.Code() == codes.Unavailable {
		c.reset()
	}
	return &DocReaderError{Code: st.Code(), Msg: st.Message()}
}

func (c *DocReaderClient) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.conn != nil {
		return c.conn.Close()
	}
	return nil
}
