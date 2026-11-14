package anandfactory

import "context"

func (c *Client) ListReleases(ctx context.Context, programID string) ([]Release, error) {
	data, err := c.get(ctx, "/programs/"+programID+"/releases")
	if err != nil {
		return nil, err
	}
	return decodeList[Release](data)
}

func (c *Client) GetRelease(ctx context.Context, id string) (*Release, error) {
	data, err := c.get(ctx, "/releases/"+id)
	if err != nil {
		return nil, err
	}
	return decode[Release](data)
}

type ReleaseCreateParams struct {
	Version  string `json:"version"`
	Notes    string `json:"notes,omitempty"`
	BuildRef string `json:"build_ref,omitempty"`
}

func (c *Client) CreateRelease(ctx context.Context, programID string, params ReleaseCreateParams) (*Release, error) {
	data, err := c.post(ctx, "/programs/"+programID+"/releases", params)
	if err != nil {
		return nil, err
	}
	return decode[Release](data)
}

type ReleaseUpdateParams struct {
	Status    string `json:"status,omitempty"`
	Notes     string `json:"notes,omitempty"`
	GitCommit string `json:"git_commit,omitempty"`
}

func (c *Client) UpdateRelease(ctx context.Context, id string, params ReleaseUpdateParams) (*Release, error) {
	data, err := c.patch(ctx, "/releases/"+id, params)
	if err != nil {
		return nil, err
	}
	return decode[Release](data)
}

func (c *Client) PublishRelease(ctx context.Context, id string) (*Release, error) {
	return c.UpdateRelease(ctx, id, ReleaseUpdateParams{Status: "published"})
}

func (c *Client) DeleteRelease(ctx context.Context, id string) error {
	return c.del(ctx, "/releases/"+id)
}

func (c *Client) LatestRelease(ctx context.Context, programID string) (*Release, error) {
	data, err := c.get(ctx, "/programs/"+programID+"/releases/latest")
	if err != nil {
		return nil, err
	}
	return decode[Release](data)
}

func (c *Client) UploadReleaseSource(ctx context.Context, releaseID, filePath string) (*Release, error) {
	data, err := c.uploadFile(ctx, "/releases/"+releaseID+"/source", "source", filePath, nil)
	if err != nil {
		return nil, err
	}
	return decode[Release](data)
}

func (c *Client) UploadReleaseBinary(ctx context.Context, releaseID, filePath string) (*Release, error) {
	data, err := c.uploadFile(ctx, "/releases/"+releaseID+"/binary", "binary", filePath, nil)
	if err != nil {
		return nil, err
	}
	return decode[Release](data)
}

func (c *Client) DownloadReleaseSource(ctx context.Context, programID, destPath string) error {
	return c.downloadToFile(ctx, "/programs/"+programID+"/source", destPath)
}

func (c *Client) DownloadReleaseBinary(ctx context.Context, programID, destPath string) error {
	return c.downloadToFile(ctx, "/programs/"+programID+"/binary", destPath)
}

func (c *Client) ListAllReleases(ctx context.Context) ([]Release, error) {
	data, err := c.get(ctx, "/program-releases")
	if err != nil {
		return nil, err
	}
	return decodeList[Release](data)
}

func (c *Client) GetProgramRelease(ctx context.Context, id string) (*Release, error) {
	data, err := c.get(ctx, "/program-releases/"+id)
	if err != nil {
		return nil, err
	}
	return decode[Release](data)
}

func (c *Client) ListProgramReleaseRuns(ctx context.Context, releaseID string) ([]TestRun, error) {
	data, err := c.get(ctx, "/program-releases/"+releaseID+"/runs")
	if err != nil {
		return nil, err
	}
	return decodeList[TestRun](data)
}
