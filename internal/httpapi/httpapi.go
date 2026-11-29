// Package httpapi exposes the restoration station's local HTTP interface.
package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"

	"github.com/rottentail/solo-0043-emberstripe/internal/capture"
	"github.com/rottentail/solo-0043-emberstripe/internal/gauge"
	"github.com/rottentail/solo-0043-emberstripe/internal/parcel"
	"github.com/rottentail/solo-0043-emberstripe/internal/register"
	"github.com/rottentail/solo-0043-emberstripe/internal/station"
	"github.com/rottentail/solo-0043-emberstripe/internal/view"
)

func New(s *station.Station) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /captures", func(w http.ResponseWriter, r *http.Request) { write(w, 200, s.Names()) })
	for action, method := range map[string]string{"header": "GET", "calibration": "GET", "register": "GET", "coverage": "GET", "trace": "GET", "audition": "GET", "compare": "GET", "overlay": "GET", "release": "POST"} {
		mux.HandleFunc(method+" /captures/{name}/"+action, func(w http.ResponseWriter, r *http.Request) {
			reel, ok := s.Reel(r.PathValue("name"))
			if !ok {
				write(w, 404, map[string]string{"error": "capture unavailable"})
				return
			}
			serveCapture(w, r, s, reel, action)
		})
	}
	// checkLineage reads an exported diagnostic PNG back and reports which
	// positions the currently registered catalog can reproduce.
	mux.HandleFunc("POST /captures/{name}/overlay/check", func(w http.ResponseWriter, r *http.Request) {
		reel, ok := s.Reel(r.PathValue("name"))
		if !ok {
			write(w, 404, map[string]string{"error": "capture unavailable"})
			return
		}
		image, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		if err != nil {
			invalid(w, "diagnostic image could not be read")
			return
		}
		text, ok := view.ReadEvidence(image, view.EvidenceKeyword)
		if !ok {
			invalid(w, "diagnostic image carries no embedded evidence")
			return
		}
		var evidence view.Evidence
		if err := json.Unmarshal(text, &evidence); err != nil {
			invalid(w, "embedded evidence is malformed")
			return
		}
		check, err := view.Compare(evidence, reel)
		if err != nil {
			invalid(w, err.Error())
			return
		}
		write(w, 200, check)
	})
	mux.HandleFunc("GET /parcels/{id}", func(w http.ResponseWriter, r *http.Request) {
		b, err := s.Store.Read(r.PathValue("id"))
		if err != nil {
			parcelError(w, err)
			return
		}
		binary(w, "application/zip", b)
	})
	mux.HandleFunc("GET /parcels/{id}/verify", func(w http.ResponseWriter, r *http.Request) {
		b, err := s.Store.Read(r.PathValue("id"))
		if err != nil {
			parcelError(w, err)
			return
		}
		v, err := parcel.Verify(b)
		if err != nil {
			parcelError(w, err)
			return
		}
		write(w, 200, v)
	})
	// Bound concurrent readers so bursts cannot multiply large image renders.
	slots := make(chan struct{}, 3)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
			mux.ServeHTTP(w, r)
		default:
			w.Header().Set("Retry-After", "1")
			write(w, 503, map[string]string{"error": "restoration station busy"})
		}
	})
}

func serveCapture(w http.ResponseWriter, r *http.Request, s *station.Station, reel *capture.Reel, action string) {
	query := r.URL.Query()
	profile := query.Get("profile")
	switch action {
	case "header":
		write(w, 200, station.Info(reel))
		return
	case "calibration":
		g, err := gauge.Measure(reel, profile)
		respond(w, g, err)
		return
	case "register", "trace", "overlay":
		frame, err := strconv.Atoi(query.Get("frame"))
		if err != nil {
			invalid(w, "frame must be an integer")
			return
		}
		if action == "overlay" {
			spec, ok := diagnosticSpec(w, query, reel, frame)
			if !ok {
				return
			}
			result, err := station.DiagnosticExport(reel, profile, spec)
			if err != nil {
				invalid(w, err.Error())
				return
			}
			w.Header().Set("Content-Type", "image/png")
			w.Header().Set("X-Emberstripe-Evidence", strconv.Itoa(len(result.Evidence)))
			binary(w, "image/png", result.PNG)
			return
		}
		row, err := strconv.Atoi(query.Get("row"))
		if err != nil {
			invalid(w, "row must be an integer")
			return
		}
		if action == "register" {
			v, err := station.Mapping(reel, frame, row)
			respond(w, v, err)
		} else {
			v, err := station.Trace(reel, profile, frame, row)
			respond(w, v, err)
		}
		return
	}
	start, a := strconv.Atoi(query.Get("start"))
	end, b := strconv.Atoi(query.Get("end"))
	if a != nil || b != nil {
		invalid(w, "start and end must be picture frame integers")
		return
	}
	window := register.Window{Start: start, End: end}
	switch action {
	case "coverage":
		v, err := station.Coverage(reel, window)
		respond(w, v, err)
	case "compare":
		v, err := station.Compare(reel, window, profile, query.Get("against"))
		respond(w, v, err)
	case "audition":
		data, err := station.Audition(reel, window, profile)
		if err != nil {
			invalid(w, err.Error())
			return
		}
		w.Header().Set("Content-Type", "audio/wav")
		http.ServeContent(w, r, "audition.wav", time.Time{}, bytes.NewReader(data))
	case "release":
		receipt, err := s.Release(reel, window, profile)
		if err != nil {
			var input *station.InvalidRenderingInput
			if errors.As(err, &input) {
				invalid(w, input.Error())
				return
			}
			write(w, 500, map[string]string{"error": "sound parcel unavailable"})
			return
		}
		w.Header().Set("Location", "/parcels/"+receipt.ID)
		write(w, 201, receipt)
	}
}
func write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func binary(w http.ResponseWriter, kind string, b []byte) {
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	_, _ = w.Write(b)
}
func invalid(w http.ResponseWriter, message string) {
	write(w, 400, map[string]string{"error": message})
}

// diagnosticSpec reads the optional local range, export size and the two
// independent probe addresses. Omitted parameters preserve the full-frame,
// scanner-native export.
func diagnosticSpec(w http.ResponseWriter, query url.Values, reel *capture.Reel, frame int) (view.Spec, bool) {
	spec := view.Spec{Frame: frame, Start: 0, End: reel.Rows}
	if raw := query.Get("row_start"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil {
			invalid(w, "row_start must be an integer")
			return view.Spec{}, false
		}
		spec.Start = value
	}
	if raw := query.Get("row_end"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil {
			invalid(w, "row_end must be an integer")
			return view.Spec{}, false
		}
		spec.End = value
	}
	for _, field := range []struct {
		name string
		dst  *int
	}{{"width", &spec.Width}, {"height", &spec.Height}} {
		raw := query.Get(field.name)
		if raw == "" {
			continue
		}
		value, err := strconv.Atoi(raw)
		if err != nil {
			invalid(w, field.name+" must be an integer")
			return view.Spec{}, false
		}
		*field.dst = value
	}
	for _, name := range []string{"probe1", "probe2"} {
		raw := query.Get(name)
		if raw == "" {
			continue
		}
		row, err := strconv.Atoi(raw)
		if err != nil {
			invalid(w, name+" must be a picture row integer")
			return view.Spec{}, false
		}
		spec.Probes = append(spec.Probes, view.ProbeSpec{Frame: frame, Row: row})
	}
	return spec, true
}
func respond(w http.ResponseWriter, value any, err error) {
	if err != nil {
		invalid(w, err.Error())
		return
	}
	write(w, 200, value)
}
func parcelError(w http.ResponseWriter, err error) {
	if os.IsNotExist(err) {
		write(w, 404, map[string]string{"error": "sound parcel missing"})
		return
	}
	write(w, 409, map[string]string{"error": "sound parcel failed integrity checks"})
}
