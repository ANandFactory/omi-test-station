package anandfactory_test

import (
	"context"
	"fmt"
	"os"

	anandfactory "anandfactory/sdk"
)

func Example() {
	c := anandfactory.New(
		os.Getenv("OMI_FCT_URL"),
		os.Getenv("OMI_FCT_TOKEN"),
	)

	ctx := context.Background()

	// List all products visible to this token
	products, err := c.ListProducts(ctx, nil)
	if err != nil {
		panic(err)
	}
	for _, p := range products {
		fmt.Printf("Product: %s (%s)\n", p.Name, p.ID)
	}
}

func Example_stationWorkflow() {
	c := anandfactory.New(
		os.Getenv("OMI_FCT_URL"),
		os.Getenv("OMI_FCT_TOKEN"),
	)

	ctx := context.Background()

	// 1. Get station's build config
	cfg, err := c.GetBuildConfig(ctx, "station-id")
	if err != nil {
		panic(err)
	}
	_ = cfg

	// 2. Download the built binary
	err = c.DownloadStationBinary(ctx, "station-id", "linux-arm64", "/tmp/station-binary.zip", nil)
	if err != nil {
		panic(err)
	}

	// 3. Upload test results after running
	run, err := c.UploadRun(ctx, "station-id", "/path/to/manifest.json", &anandfactory.UploadRunOptions{
		ResultsPath: "/path/to/results.json",
	})
	if err != nil {
		panic(err)
	}
	fmt.Printf("Run %s: %s\n", run.RunID, run.Verdict)
}

func Example_releaseWorkflow() {
	c := anandfactory.New(
		os.Getenv("OMI_FCT_URL"),
		os.Getenv("OMI_FCT_TOKEN"),
	)

	ctx := context.Background()

	// Create a release
	rel, err := c.CreateRelease(ctx, "program-id", anandfactory.ReleaseCreateParams{
		Version:  "v1.2.0",
		BuildRef: "v1.2.0",
		Notes:    "Acoustic test improvements",
	})
	if err != nil {
		panic(err)
	}

	// Upload source
	_, err = c.UploadReleaseSource(ctx, rel.ID, "/path/to/source.tar.gz")
	if err != nil {
		panic(err)
	}

	// Publish
	_, err = c.PublishRelease(ctx, rel.ID)
	if err != nil {
		panic(err)
	}

	fmt.Printf("Published release %s\n", rel.Version)
}

func Example_deviceLookup() {
	c := anandfactory.New(
		os.Getenv("OMI_FCT_URL"),
		os.Getenv("OMI_FCT_TOKEN"),
	)

	ctx := context.Background()

	// Look up a device by serial number
	dev, err := c.LookupDevice(ctx, anandfactory.DeviceLookupParams{
		Serial: "OMI-ABCD1234",
	})
	if err != nil {
		if anandfactory.IsNotFound(err) {
			fmt.Println("Device not found")
			return
		}
		panic(err)
	}
	fmt.Printf("Device %s: status=%s product=%s\n", dev.Serial, dev.Status, dev.ProductID)
}
