package anandfactory

import (
	"context"
	"fmt"
)

func (c *Client) ListPatches(ctx context.Context, revisionID string, opts *ListOptions) ([]RevisionPatch, error) {
	data, err := c.get(ctx, appendListQuery("/revisions/"+revisionID+"/patches", opts))
	if err != nil {
		return nil, err
	}
	return decodeList[RevisionPatch](data)
}

func (c *Client) GetPatch(ctx context.Context, id string) (*RevisionPatch, error) {
	data, err := c.get(ctx, "/patches/"+id)
	if err != nil {
		return nil, err
	}
	return decode[RevisionPatch](data)
}

type PatchCreateParams struct {
	Subject string `json:"subject"`
	Body    string `json:"body,omitempty"`
}

func (c *Client) CreatePatch(ctx context.Context, revisionID string, params PatchCreateParams) (*RevisionPatch, error) {
	data, err := c.post(ctx, "/revisions/"+revisionID+"/patches", params)
	if err != nil {
		return nil, err
	}
	return decode[RevisionPatch](data)
}

func (c *Client) UpdatePatch(ctx context.Context, id string, params PatchCreateParams) (*RevisionPatch, error) {
	data, err := c.patch(ctx, "/patches/"+id, params)
	if err != nil {
		return nil, err
	}
	return decode[RevisionPatch](data)
}

func (c *Client) DeletePatch(ctx context.Context, id string) error {
	return c.del(ctx, "/patches/"+id)
}

func (c *Client) ListPatchFiles(ctx context.Context, patchID string, opts *ListOptions) ([]PatchFile, error) {
	data, err := c.get(ctx, appendListQuery("/patches/"+patchID+"/files", opts))
	if err != nil {
		return nil, err
	}
	return decodeList[PatchFile](data)
}

func (c *Client) UploadPatchFile(ctx context.Context, patchID, filePath string, replacesFileID *uint) (*PatchFile, error) {
	fields := map[string]string{}
	if replacesFileID != nil {
		fields["replaces_file_id"] = fmt.Sprintf("%d", *replacesFileID)
	}
	data, err := c.uploadFile(ctx, "/patches/"+patchID+"/files", "file", filePath, fields)
	if err != nil {
		return nil, err
	}
	return decode[PatchFile](data)
}

func (c *Client) DownloadPatchFile(ctx context.Context, patchID string, fileID uint, destPath string) error {
	return c.downloadToFile(ctx, fmt.Sprintf("/patches/%s/files/%d/download", patchID, fileID), destPath)
}

func (c *Client) DeletePatchFile(ctx context.Context, patchID string, fileID uint) error {
	return c.del(ctx, fmt.Sprintf("/patches/%s/files/%d", patchID, fileID))
}

func (c *Client) ListPatchComments(ctx context.Context, patchID string, opts *ListOptions) ([]PatchComment, error) {
	data, err := c.get(ctx, appendListQuery("/patches/"+patchID+"/comments", opts))
	if err != nil {
		return nil, err
	}
	return decodeList[PatchComment](data)
}

func (c *Client) CreatePatchComment(ctx context.Context, patchID, body string) (*PatchComment, error) {
	data, err := c.post(ctx, "/patches/"+patchID+"/comments", map[string]string{"body": body})
	if err != nil {
		return nil, err
	}
	return decode[PatchComment](data)
}

func (c *Client) DeletePatchComment(ctx context.Context, patchID string, commentID uint) error {
	return c.del(ctx, fmt.Sprintf("/patches/%s/comments/%d", patchID, commentID))
}

func (c *Client) LinkPatchRun(ctx context.Context, patchID, testRunID string) error {
	_, err := c.post(ctx, "/patches/"+patchID+"/runs", map[string]string{"test_run_id": testRunID})
	return err
}

func (c *Client) SubmitPatch(ctx context.Context, id string) (*RevisionPatch, error) {
	data, err := c.post(ctx, "/patches/"+id+"/submit", nil)
	if err != nil {
		return nil, err
	}
	return decode[RevisionPatch](data)
}

func (c *Client) ApplyPatch(ctx context.Context, id string) (*RevisionPatch, error) {
	data, err := c.post(ctx, "/patches/"+id+"/apply", nil)
	if err != nil {
		return nil, err
	}
	return decode[RevisionPatch](data)
}

func (c *Client) RejectPatch(ctx context.Context, id, reason string) (*RevisionPatch, error) {
	data, err := c.post(ctx, "/patches/"+id+"/reject", map[string]string{"reason": reason})
	if err != nil {
		return nil, err
	}
	return decode[RevisionPatch](data)
}

func (c *Client) ResubmitPatch(ctx context.Context, id string) (*RevisionPatch, error) {
	data, err := c.post(ctx, "/patches/"+id+"/resubmit", nil)
	if err != nil {
		return nil, err
	}
	return decode[RevisionPatch](data)
}

// Legacy program patch sets

func (c *Client) ListProgramPatchSets(ctx context.Context, programID string, opts *ListOptions) ([]PatchSet, error) {
	data, err := c.get(ctx, appendListQuery("/programs/"+programID+"/patches", opts))
	if err != nil {
		return nil, err
	}
	return decodeList[PatchSet](data)
}

func (c *Client) DownloadProgramPatchSet(ctx context.Context, programID, destPath string) error {
	return c.downloadToFile(ctx, "/programs/"+programID+"/patches/download", destPath)
}
