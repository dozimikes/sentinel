package camera

import (
	"encoding/base64"
	"fmt"
)

// NALUnitType mirrors the H.264 spec NAL unit type values.
type NALUnitType uint8

const (
	NALUnspecified    NALUnitType = 0
	NALNonIDRSlice    NALUnitType = 1
	NALDataPartitionA NALUnitType = 2
	NALDataPartitionB NALUnitType = 3
	NALDataPartitionC NALUnitType = 4
	NALIDRSlice       NALUnitType = 5
	NALSEI            NALUnitType = 6
	NALSPS            NALUnitType = 7
	NALPPS            NALUnitType = 8
	NALAUD            NALUnitType = 9
	NALEndOfSequence  NALUnitType = 10
	NALEndOfStream    NALUnitType = 11
	NALFillerData     NALUnitType = 12
	NALSPSExtension   NALUnitType = 13
	NALSTAPAHeader    NALUnitType = 24
	NALSTAPBHeader    NALUnitType = 25
	NALMTAPShort      NALUnitType = 26
	NALMTAPLong       NALUnitType = 27
	NALFUAHeader      NALUnitType = 28
	NALFUBHeader      NALUnitType = 29
)

// IsKeyFrame returns true if the Annex-B buffer contains an IDR NAL unit.
func IsKeyFrame(annexB []byte) bool {
	return containsNALType(annexB, NALIDRSlice)
}

// ContainsSPS returns true when the buffer contains a Sequence Parameter Set.
func ContainsSPS(annexB []byte) bool {
	return containsNALType(annexB, NALSPS)
}

// ContainsPPS returns true when the buffer contains a Picture Parameter Set.
func ContainsPPS(annexB []byte) bool {
	return containsNALType(annexB, NALPPS)
}

// NALType returns the NAL unit type of the first NAL unit in the Annex-B stream.
func NALType(annexB []byte) NALUnitType {
	nals := splitAnnexB(annexB)
	if len(nals) == 0 || len(nals[0]) == 0 {
		return NALUnspecified
	}
	return NALUnitType(nals[0][0] & 0x1F)
}

// DecodeParameterSets decodes base64-encoded SPS and PPS from SDP
// sprop-parameter-sets and returns raw byte slices.
func DecodeParameterSets(spsB64, ppsB64 string) (sps, pps []byte, err error) {
	if spsB64 != "" {
		sps, err = base64.StdEncoding.DecodeString(spsB64)
		if err != nil {
			return nil, nil, fmt.Errorf("codec: SPS base64 decode: %w", err)
		}
	}
	if ppsB64 != "" {
		pps, err = base64.StdEncoding.DecodeString(ppsB64)
		if err != nil {
			return nil, nil, fmt.Errorf("codec: PPS base64 decode: %w", err)
		}
	}
	return sps, pps, nil
}

// BuildParameterSetAnnexB returns an Annex-B buffer with SPS then PPS.
func BuildParameterSetAnnexB(sps, pps []byte) []byte {
	var nals [][]byte
	if len(sps) > 0 {
		nals = append(nals, sps)
	}
	if len(pps) > 0 {
		nals = append(nals, pps)
	}
	return buildAnnexB(nals)
}

// StripAnnexBStartCodes returns zero-allocation sub-slices of the source
// buffer — one per NAL unit — with start codes removed. The returned slices
// share memory with annexB; callers must copy if they need to retain them.
func StripAnnexBStartCodes(annexB []byte) [][]byte {
	return splitAnnexB(annexB)
}

// ---------------------------------------------------------------------------
// Internal helpers
// ---------------------------------------------------------------------------

func containsNALType(annexB []byte, t NALUnitType) bool {
	for _, nal := range splitAnnexB(annexB) {
		if len(nal) > 0 && NALUnitType(nal[0]&0x1F) == t {
			return true
		}
	}
	return false
}

// splitAnnexB splits an Annex-B stream into NAL unit sub-slices without
// allocating new backing arrays. Each returned slice is a sub-slice of data.
//
// Handles both 4-byte (0x00000001) and 3-byte (0x000001) start codes.
// The function scans linearly; 4-byte codes are detected before 3-byte to
// avoid mis-parsing.
func splitAnnexB(data []byte) [][]byte {
	var nals [][]byte
	start := -1 // byte offset of the current NAL unit payload

	for i := 0; i < len(data); {
		sc4 := i+4 <= len(data) &&
			data[i] == 0x00 && data[i+1] == 0x00 &&
			data[i+2] == 0x00 && data[i+3] == 0x01

		sc3 := !sc4 && i+3 <= len(data) &&
			data[i] == 0x00 && data[i+1] == 0x00 && data[i+2] == 0x01

		if sc4 || sc3 {
			if start >= 0 {
				// Trim trailing zero-bytes from the previous NAL unit
				// (Annex-B byte-stuffing can leave 0x00 before a start code).
				end := i
				for end > start && data[end-1] == 0x00 {
					end--
				}
				if end > start {
					nals = append(nals, data[start:end])
				}
			}
			if sc4 {
				start = i + 4
				i += 4
			} else {
				start = i + 3
				i += 3
			}
			continue
		}
		i++
	}

	if start >= 0 && start < len(data) {
		nals = append(nals, data[start:])
	}
	return nals
}
