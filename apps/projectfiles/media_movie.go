// INPUT: ISO base media and QuickTime boxes from an immutable bounded file snapshot.
// OUTPUT: Movie type and validation that common movie references are local.
// POS: Restricts movie playback to containers that carry their own sample data.
package projectfiles

import (
	"context"
	"encoding/binary"
)

func movieBrand(data []byte) mediaKind {
	kind, body, _ := nextMovieBox(data)
	if kind != "ftyp" || len(body) < 8 || len(body)%4 != 0 {
		return ""
	}
	classify := func(brand string) mediaKind {
		switch brand {
		case "qt  ":
			return mediaMOV
		case "M4A ", "M4B ":
			return mediaM4A
		case "isom", "iso2", "iso3", "iso4", "iso5", "iso6", "iso7", "iso8", "iso9", "mp41", "mp42", "avc1", "hvc1", "dash", "M4V ", "MSNV":
			return mediaMP4
		}
		return ""
	}
	major := string(body[:4])
	switch major {
	case "avif", "avis", "heic", "heix", "hevc", "hevx", "mif1", "msf1":
		return ""
	}
	if media := classify(major); media != "" {
		return media
	}
	for at := 8; at < len(body); at += 4 {
		if media := classify(string(body[at : at+4])); media != "" {
			return media
		}
	}
	return ""
}

func nextMovieBox(data []byte) (kind string, body, remaining []byte) {
	if len(data) < 8 {
		return "", nil, nil
	}
	size := uint64(binary.BigEndian.Uint32(data[:4]))
	header := 8
	switch size {
	case 0:
		size = uint64(len(data))
	case 1:
		if len(data) < 16 {
			return "", nil, nil
		}
		size = binary.BigEndian.Uint64(data[8:16])
		header = 16
	}
	if size < uint64(header) || size > uint64(len(data)) {
		return "", nil, nil
	}
	return string(data[4:8]), data[header:int(size)], data[int(size):]
}

type movieScan struct {
	ctx       context.Context
	boxesLeft int
}

func isLocalMovie(ctx context.Context, data []byte) bool {
	scan := movieScan{ctx: ctx, boxesLeft: 65_536}
	var movie, samples bool
	for len(data) != 0 {
		if !scan.claimBox() {
			return false
		}
		kind, body, rest := nextMovieBox(data)
		switch kind {
		case "":
			return false
		case "moov":
			if len(body) == 0 || !scan.localReferences(body, 0) {
				return false
			}
			movie = true
		case "mdat":
			samples = samples || len(body) != 0
		}
		data = rest
	}
	return movie && samples
}

func (s *movieScan) claimBox() bool {
	s.boxesLeft--
	return s.boxesLeft >= 0 && s.ctx.Err() == nil
}

func (s *movieScan) localReferences(data []byte, depth int) bool {
	if depth > 5 {
		return false
	}
	for len(data) > 0 {
		if !s.claimBox() {
			return false
		}
		kind, body, rest := nextMovieBox(data)
		switch kind {
		case "", "rmra", "cmov":
			return false
		case "trak", "mdia", "minf", "dinf":
			if !s.localReferences(body, depth+1) {
				return false
			}
		case "dref":
			if !s.localDataReferences(body) {
				return false
			}
		}
		data = rest
	}
	return true
}

func (s *movieScan) localDataReferences(data []byte) bool {
	if len(data) < 8 || binary.BigEndian.Uint32(data[:4]) != 0 {
		return false
	}
	count := binary.BigEndian.Uint32(data[4:8])
	data = data[8:]
	for count > 0 {
		if !s.claimBox() {
			return false
		}
		kind, body, rest := nextMovieBox(data)
		if (kind != "url " && kind != "urn " && kind != "alis") || len(body) != 4 || binary.BigEndian.Uint32(body) != 1 {
			return false
		}
		data = rest
		count--
	}
	return len(data) == 0
}
