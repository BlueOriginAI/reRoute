package cli

import (
	"context"
	"os"

	"github.com/remocode/reroute/internal/rerouteapp"
)

func rerouteImageMCP() error {
	engine, err := rerouteapp.Images()
	if err != nil {
		return err
	}
	defer engine.Close()
	return engine.Serve(context.Background(), os.Stdin, os.Stdout)
}
