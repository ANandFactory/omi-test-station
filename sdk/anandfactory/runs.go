package anandfactory

import "context"

func (c *Client) ListRuns(ctx context.Context, stationID string) ([]TestRun, error) {
	path := "/runs"
	if stationID != "" {
		path += "?station=" + stationID
	}
	data, err := c.get(ctx, path)
	if err != nil {
		return nil, err
	}
	return decodeList[TestRun](data)
}

func (c *Client) ListStationRuns(ctx context.Context, stationID string) ([]TestRun, error) {
	data, err := c.get(ctx, "/stations/"+stationID+"/runs")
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
