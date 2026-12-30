// Command source indexes one explicitly selected folder in memory.
// Usage: go run ./examples/source /path/to/photos
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"

	"github.com/zhoushoujianwork/rollmori/core/pkg/source"
	"github.com/zhoushoujianwork/rollmori/core/pkg/source/local"
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: source <directory>")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := index(ctx, local.Directory{Name: "Photos", Path: os.Args[1]}); err != nil {
		log.Fatal(err)
	}
}

func index(ctx context.Context, scanner source.Scanner) error {
	catalog, err := source.Open(":memory:")
	if err != nil {
		return err
	}
	defer catalog.Close()
	stats, err := scanner.Scan(ctx, catalog, nil)
	if err != nil {
		return err
	}
	assets, err := catalog.Assets(10)
	if err != nil {
		return err
	}
	fmt.Printf("%s: %d indexed, %d new, %d duplicates\n", scanner.Kind(), stats.MediaIndexed, stats.NewAssets, stats.DuplicateHits)
	for _, asset := range assets {
		fmt.Println(asset.ID, asset.MediaType)
	}
	return nil
}
