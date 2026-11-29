// Command emit writes a sample-reel window as FLAC for codec fixtures.
package main

import (
	"flag"
	"log"
	"os"

	"github.com/rottentail/solo-0043-emberstripe/internal/capture"
	"github.com/rottentail/solo-0043-emberstripe/internal/flac"
	"github.com/rottentail/solo-0043-emberstripe/internal/gauge"
	"github.com/rottentail/solo-0043-emberstripe/internal/readout"
	"github.com/rottentail/solo-0043-emberstripe/internal/register"
)

func main() {
	scans := flag.String("scans", "var/scans", "scanner catalog")
	out := flag.String("out", "cinder-window.flac", "output file")
	flag.Parse()
	catalog, err := capture.LoadCatalog(*scans)
	if err != nil {
		log.Fatal(err)
	}
	reel, ok := catalog["cinder-a"]
	if !ok {
		log.Fatal("cinder-a missing")
	}
	g, err := gauge.Measure(reel, "bench")
	if err != nil {
		log.Fatal(err)
	}
	rendered := readout.Extract(reel, g, register.Window{Start: 1, End: 4})
	media, err := flac.Encode(register.Rate(reel.Header), rendered.Samples)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(*out, media, 0o644); err != nil {
		log.Fatal(err)
	}
}
