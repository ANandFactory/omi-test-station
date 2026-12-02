package anandfactory

import "context"

func (c *Client) ListRuns(ctx context.Context, stationID string, opts *ListOptions) ([]TestRun, error) {
	path := "/runs"
	if stationID != "" {
		path += "?station=" + stationID
	}
	data, err := c.get(ctx, appendListQuery(path, opts))
	if err != nil {
		return nil, err
	}
	return decodeList[TestRun](data)
}

func (c *Client) ListStationRuns(ctx context.Context, stationID string, opts *ListOptions) ([]TestRun, error) {
	data, err := c.get(ctx, appendListQuery("/stations/"+stationID+"/runs", opts))
	if err != nil {
		return nil, err
	}
	return decodeList[TestRun](data)
}

func (c *Client) GetRun(ctx context.Context, stationID, runID string) (*TestRun, error) {
	data, err := c.get(ctx, "/stations/"+stationID+"/runs/"+runID)
	if err != nil {
		return nil, err
	}
	return decode[TestRun](data)
}

func (c *Client) GetRunLog(ctx context.Context, stationID, runID string) ([]byte, error) {
	return c.get(ctx, "/stations/"+stationID+"/runs/"+runID+"/log")
}
