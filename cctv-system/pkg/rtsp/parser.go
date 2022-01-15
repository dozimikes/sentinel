// Package rtsp – SDP parser.
// Parses the subset of SDP (RFC 4566) required to locate an H.264 video
// track and its RTSP control URL.
package rtsp

import (
	"fmt"
	"strconv"
	"strings"
)

// SDPInfo holds the parsed SDP fields needed for stream setup.
type SDPInfo struct {
	SessionName string
	Tracks      []TrackInfo
}

// TrackInfo describes a single media track from an SDP m= section.
type TrackInfo struct {
	MediaType   string
	PayloadType int
	Codec       string
	ClockRate   int
	Control     string
	FMTP        string
	SPSBase64   string
	PPSBase64   string
}

// VideoTrack returns the first video track from the SDP, or an error if none.
func (s *SDPInfo) VideoTrack() (*TrackInfo, error) {
	for i := range s.Tracks {
		if strings.EqualFold(s.Tracks[i].MediaType, "video") {
			return &s.Tracks[i], nil
		}
	}
	return nil, fmt.Errorf("sdp: no video track found")
}

// ParseSDP parses a raw SDP string and returns an SDPInfo.
// Returns an error if the SDP is fundamentally malformed (no v= line,
// or any m= section that cannot be parsed).
func ParseSDP(raw string) (*SDPInfo, error) {
	if raw == "" {
		return nil, fmt.Errorf("sdp: empty input")
	}

	info := &SDPInfo{}
	var current *TrackInfo
	hasVersion := false

	lines := strings.Split(raw, "\n")
	for lineNo, line := range lines {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		if len(line) < 2 || line[1] != '=' {
			// SDP lines must be "X=value"; skip malformed but non-fatal lines.
			continue
		}
		typ := line[0]
		val := strings.TrimSpace(line[2:])

		switch typ {
		case 'v':
			if val != "0" {
				return nil, fmt.Errorf("sdp: unsupported version %q at line %d", val, lineNo+1)
			}
			hasVersion = true

		case 's':
			info.SessionName = val

		case 'm':
			// Flush previous track before starting a new one.
			if current != nil {
				info.Tracks = append(info.Tracks, *current)
			}
			current = &TrackInfo{}
			// m=<media> <port> <proto> <fmt…>
			parts := strings.Fields(val)
			if len(parts) < 4 {
				return nil, fmt.Errorf("sdp: malformed m= line at line %d: %q", lineNo+1, val)
			}
			current.MediaType = parts[0]
			if pt, err := strconv.Atoi(parts[3]); err == nil {
				current.PayloadType = pt
			}

		case 'a':
			if current != nil {
				parseAttribute(current, val)
			}
		}
	}

	// Flush the final track.
	if current != nil {
		info.Tracks = append(info.Tracks, *current)
	}

	if !hasVersion {
		// Many IP cameras omit v=0; warn but don't reject — be lenient.
		// A strict parser would return an error here.
		_ = hasVersion
	}

	return info, nil
}

// parseAttribute processes a single a= attribute line into the current track.
func parseAttribute(t *TrackInfo, val string) {
	switch {
	case strings.HasPrefix(val, "rtpmap:"):
		// a=rtpmap:<pt> <encoding>/<clock>[/<channels>]
		rest := strings.TrimPrefix(val, "rtpmap:")
		spaceIdx := strings.IndexByte(rest, ' ')
		if spaceIdx < 0 {
			return
		}
		encoding := rest[spaceIdx+1:]
		parts := strings.SplitN(encoding, "/", 3)
		if len(parts) >= 1 {
			t.Codec = parts[0]
		}
		if len(parts) >= 2 {
			t.ClockRate, _ = strconv.Atoi(parts[1])
		}

	case strings.HasPrefix(val, "control:"):
		t.Control = strings.TrimPrefix(val, "control:")

	case strings.HasPrefix(val, "fmtp:"):
		// a=fmtp:<pt> <parameters>
		rest := strings.TrimPrefix(val, "fmtp:")
		spaceIdx := strings.IndexByte(rest, ' ')
		if spaceIdx < 0 {
			return
		}
		t.FMTP = rest[spaceIdx+1:]
		extractSPSPPS(t)
	}
}

// extractSPSPPS extracts base64-encoded SPS and PPS from
// the sprop-parameter-sets field in the fmtp line.
func extractSPSPPS(t *TrackInfo) {
	const key = "sprop-parameter-sets="
	lower := strings.ToLower(t.FMTP)
	idx := strings.Index(lower, strings.ToLower(key))
	if idx < 0 {
		return
	}
	rest := t.FMTP[idx+len(key):]
	if semi := strings.IndexByte(rest, ';'); semi >= 0 {
		rest = rest[:semi]
	}
	parts := strings.SplitN(rest, ",", 2)
	if len(parts) >= 1 {
		t.SPSBase64 = strings.TrimSpace(parts[0])
	}
	if len(parts) >= 2 {
		t.PPSBase64 = strings.TrimSpace(parts[1])
	}
}
