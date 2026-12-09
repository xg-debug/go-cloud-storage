package fileclient

import (
	"context"
	"errors"

	contracts "go-cloud-storage/backend/pkg/contracts"
	rpc "go-cloud-storage/backend/pkg/rpc"
	ports "go-cloud-storage/backend/services/ai-service/internal/ports"
)

type Client struct{ RPC *rpc.Client }

func (c *Client) Get(ctx context.Context, userID int, fileID string) (*contracts.FileMetadata, error) {
	var out contracts.FileMetadata
	if err := c.RPC.Call(ctx, "files/get", contracts.FileRequest{UserID: userID, ID: fileID}, &out); err != nil {
		var remote *rpc.RPCError
		if errors.As(err, &remote) && remote.Status == 404 {
			return nil, ports.ErrFileNotFound
		}
		return nil, err
	}
	return &out, nil
}

func (c *Client) ListByExtensions(ctx context.Context, userID int, extensions []string, offset, limit int) ([]contracts.FileMetadata, error) {
	var out []contracts.FileMetadata
	if err := c.RPC.Call(ctx, "files/list-indexable", contracts.FileRequest{
		UserID: userID, Extensions: extensions, Offset: offset, Limit: limit,
	}, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) ListSubtreeFileIDs(ctx context.Context, userID int, folderID string, extensions []string, limit int) ([]string, error) {
	var out []string
	if err := c.RPC.Call(ctx, "files/subtree-ids", contracts.FileRequest{
		UserID: userID, FolderID: folderID, Extensions: extensions, Limit: limit,
	}, &out); err != nil {
		return nil, err
	}
	return out, nil
}
