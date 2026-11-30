package anandfactory

import (
	"context"
	"fmt"
	"net/url"
)

func (c *Client) ListRevisionFiles(ctx context.Context, revisionID string, opts *ListOptions) ([]RevisionFile, error) {
	data, err := c.get(ctx, appendListQuery("/revisions/"+revisionID+"/files", opts))
	if err != nil {
		return nil, err
	}
	return decodeList[RevisionFile](data)
}

type FileUploadParams struct {
	Category    string
	Part        string
	Phase       string
	Description string
}

func (c *Client) UploadRevisionFile(ctx context.Context, revisionID, filePath string, params FileUploadParams) (*RevisionFile, error) {
	fields := map[string]string{}
	if params.Category != "" {
		fields["category"] = params.Category
	}
	if params.Part != "" {
		fields["part"] = params.Part
	}
	if params.Phase != "" {
		fields["phase"] = params.Phase
	}
	if params.Description != "" {
		fields["description"] = params.Description
	}
	data, err := c.uploadFile(ctx, "/revisions/"+revisionID+"/files", "file", filePath, fields)
	if err != nil {
		return nil, err
	}
	return decode[RevisionFile](data)
}

type FileUpdateParams struct {
	Part        string `json:"part,omitempty"`
	Phase       string `json:"phase,omitempty"`
	Description string `json:"description,omitempty"`
	Category    string `json:"category,omitempty"`
}

func (c *Client) UpdateRevisionFile(ctx context.Context, fileID uint, params FileUpdateParams) (*RevisionFile, error) {
	data, err := c.patch(ctx, fmt.Sprintf("/revision-files/%d", fileID), params)
	if err != nil {
		return nil, err
	}
	return decode[RevisionFile](data)
}

func (c *Client) DownloadRevisionFile(ctx context.Context, fileID uint, destPath string) error {
	return c.downloadToFile(ctx, fmt.Sprintf("/revision-files/%d/download", fileID), destPath)
}

func (c *Client) DeleteRevisionFile(ctx context.Context, fileID uint) error {
	return c.del(ctx, fmt.Sprintf("/revision-files/%d", fileID))
}

// DownloadRevisionFilesZip downloads matching revision files as a ZIP archive.
func (c *Client) DownloadRevisionFilesZip(ctx context.Context, revisionID, destPath string, opts *FileFilterParams) error {
	path := "/revisions/" + revisionID + "/files/download"
	if opts != nil {
		q := url.Values{}
		if opts.Part != "" {
			q.Set("part", opts.Part)
		}
		if opts.Phase != "" {
			q.Set("phase", opts.Phase)
		}
		if opts.Category != "" {
			q.Set("category", opts.Category)
		}
		if qs := q.Encode(); qs != "" {
			path += "?" + qs
		}
	}
	return c.downloadToFile(ctx, path, destPath)
}

type FileFilterParams struct {
	Part     string
	Phase    string
	Category string
}

func (c *Client) ListFileDownloadLogs(ctx context.Context, revisionID string, opts *ListOptions) ([]FileDownloadLog, error) {
	data, err := c.get(ctx, appendListQuery("/revisions/"+revisionID+"/files/downloads", opts))
	if err != nil {
		return nil, err
	}
	return decodeList[FileDownloadLog](data)
}
