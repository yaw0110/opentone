package local

import (
	"bytes"
	"encoding/binary"
	"io"
	"strings"
)

// Sniff names the format from the first bytes (files are often misnamed: an MP4 saved as .aac).
// It returns the extension to treat the file as, or fallback when the bytes say nothing.
func Sniff(r io.ReadSeeker, fallback string) string {
	b := readAt(r, 0, 64)
	switch {
	case len(b) >= 12 && string(b[4:8]) == "ftyp":
		return "m4a"
	case bytes.HasPrefix(b, []byte("fLaC")):
		return "flac"
	case bytes.HasPrefix(b, []byte("OggS")):
		if bytes.Contains(readAt(r, 0, 512), []byte("OpusHead")) {
			return "opus"
		}
		return "ogg"
	case len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WAVE":
		return "wav"
	case bytes.HasPrefix(b, []byte("ID3")):
		return "mp3"
	case len(b) >= 2 && b[0] == 0xFF && b[1]&0xF6 == 0xF0: // ADTS: sync, layer 00
		return "aac"
	case len(b) >= 2 && b[0] == 0xFF && b[1]&0xE0 == 0xE0:
		return "mp3"
	}
	return fallback
}

// Duration reads the length in seconds of an audio file from its headers, without decoding.
// format is what Sniff returned. 0 means unknown.
func Duration(r io.ReadSeeker, size int64, format string) int {
	var sec float64
	switch format {
	case "mp3":
		sec = mp3Duration(r, size)
	case "flac":
		sec = flacDuration(r)
	case "m4a", "mp4":
		sec = mp4Duration(r, size)
	case "aac":
		sec = adtsDuration(r, size)
	case "wav":
		sec = wavDuration(r)
	case "ogg", "opus":
		sec = oggDuration(r, size)
	}
	if sec <= 0 || sec > 24*3600 {
		return 0
	}
	return int(sec + 0.5)
}

func readAt(r io.ReadSeeker, off int64, n int) []byte {
	if _, err := r.Seek(off, io.SeekStart); err != nil {
		return nil
	}
	b := make([]byte, n)
	m, _ := io.ReadFull(r, b)
	return b[:m]
}

// ---- mp3 ----

var mp3Bitrates = [2][3][16]int{ // [mpeg1?][layer-1][index] kbps
	{ // MPEG-2 / 2.5
		{0, 32, 48, 56, 64, 80, 96, 112, 128, 144, 160, 176, 192, 224, 256, 0},
		{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0},
		{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0},
	},
	{ // MPEG-1
		{0, 32, 64, 96, 128, 160, 192, 224, 256, 288, 320, 352, 384, 416, 448, 0},
		{0, 32, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 384, 0},
		{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0},
	},
}

var mp3Rates = [4][3]int{ // [version bits][index]
	{11025, 12000, 8000}, // 2.5
	{0, 0, 0},            // reserved
	{22050, 24000, 16000},
	{44100, 48000, 32000},
}

type mp3Frame struct {
	mpeg1           bool
	layer           int // 1..3
	bitrate, rate   int // kbps, Hz
	mono, crc       bool
	samplesPerFrame int
}

func parseMP3Header(h []byte) (mp3Frame, bool) {
	var f mp3Frame
	if len(h) < 4 || h[0] != 0xFF || h[1]&0xE0 != 0xE0 {
		return f, false
	}
	ver := (h[1] >> 3) & 3
	layerBits := (h[1] >> 1) & 3
	bi := int(h[2] >> 4)
	ri := int((h[2] >> 2) & 3)
	if ver == 1 || layerBits == 0 || bi == 0 || bi == 15 || ri == 3 {
		return f, false
	}
	f.mpeg1 = ver == 3
	f.layer = 4 - int(layerBits)
	m := 0
	if f.mpeg1 {
		m = 1
	}
	f.bitrate = mp3Bitrates[m][f.layer-1][bi]
	f.rate = mp3Rates[ver][ri]
	f.mono = h[3]>>6 == 3
	f.crc = h[1]&1 == 0 // protection bit 0: a 16-bit CRC follows the header
	switch {
	case f.layer == 1:
		f.samplesPerFrame = 384
	case f.layer == 2 || f.mpeg1:
		f.samplesPerFrame = 1152
	default:
		f.samplesPerFrame = 576
	}
	return f, f.bitrate > 0 && f.rate > 0
}

func mp3Duration(r io.ReadSeeker, size int64) float64 {
	start := int64(0)
	if h := readAt(r, 0, 10); len(h) == 10 && string(h[:3]) == "ID3" {
		start = 10 + int64(h[6]&0x7f)<<21 | int64(h[7]&0x7f)<<14 | int64(h[8]&0x7f)<<7 | int64(h[9]&0x7f)
		if h[5]&0x10 != 0 {
			start += 10 // footer
		}
	}
	buf := readAt(r, start, 64<<10)
	for i := 0; i+4 <= len(buf); i++ {
		f, ok := parseMP3Header(buf[i:])
		if !ok {
			continue
		}
		frameStart := start + int64(i)
		// Xing / Info: after the side information of the first frame.
		side := 32
		switch {
		case f.mpeg1 && f.mono:
			side = 17
		case !f.mpeg1 && !f.mono:
			side = 17
		case !f.mpeg1 && f.mono:
			side = 9
		}
		hdr := 4
		if f.crc {
			hdr = 6
		}
		if x := i + hdr + side; x+12 <= len(buf) {
			if tag := string(buf[x : x+4]); tag == "Xing" || tag == "Info" {
				if binary.BigEndian.Uint32(buf[x+4:])&1 != 0 {
					frames := binary.BigEndian.Uint32(buf[x+8:])
					return float64(frames) * float64(f.samplesPerFrame) / float64(f.rate)
				}
			}
		}
		if v := i + 4 + 32; v+18 <= len(buf) && string(buf[v:v+4]) == "VBRI" {
			frames := binary.BigEndian.Uint32(buf[v+14:])
			return float64(frames) * float64(f.samplesPerFrame) / float64(f.rate)
		}
		audio := size - frameStart
		if t := readAt(r, size-128, 3); string(t) == "TAG" {
			audio -= 128
		}
		return float64(audio) * 8 / float64(f.bitrate*1000)
	}
	return 0
}

// ---- aac (ADTS) ----

var adtsRates = [...]int{96000, 88200, 64000, 48000, 44100, 32000, 24000, 22050, 16000, 12000, 11025, 8000, 7350}

// adtsDuration estimates from the average size of the first frames (raw AAC has no index).
func adtsDuration(r io.ReadSeeker, size int64) float64 {
	buf := readAt(r, 0, 256<<10)
	rate, frames, bytesSeen := 0, 0, 0
	for i := 0; i+7 <= len(buf) && frames < 400; {
		h := buf[i:]
		if h[0] != 0xFF || h[1]&0xF6 != 0xF0 {
			if frames == 0 {
				i++
				continue
			}
			break
		}
		ri := int(h[2]>>2) & 0xF
		n := int(h[3]&0x03)<<11 | int(h[4])<<3 | int(h[5])>>5
		if ri >= len(adtsRates) || n < 7 {
			break
		}
		rate = adtsRates[ri]
		frames++
		bytesSeen += n
		i += n
	}
	if frames < 2 || rate == 0 {
		return 0
	}
	avg := float64(bytesSeen) / float64(frames)
	return float64(size) / avg * 1024 / float64(rate)
}

// ---- flac ----

func flacDuration(r io.ReadSeeker) float64 {
	b := readAt(r, 0, 4+4+34)
	if len(b) < 42 || string(b[:4]) != "fLaC" || b[4]&0x7f != 0 {
		return 0
	}
	si := b[8:]
	rate := int(si[10])<<12 | int(si[11])<<4 | int(si[12])>>4
	total := int64(si[13]&0x0f)<<32 | int64(binary.BigEndian.Uint32(si[14:18]))
	if rate == 0 {
		return 0
	}
	return float64(total) / float64(rate)
}

// ---- mp4 ----

func mp4Duration(r io.ReadSeeker, size int64) float64 {
	moov, moovSize := findBox(r, 0, size, "moov")
	if moov < 0 {
		return 0
	}
	mvhd, _ := findBox(r, moov+8, moov+moovSize, "mvhd")
	if mvhd < 0 {
		return 0
	}
	b := readAt(r, mvhd+8, 32)
	if len(b) < 20 {
		return 0
	}
	var scale, dur uint64
	if b[0] == 1 {
		if len(b) < 32 {
			return 0
		}
		scale = uint64(binary.BigEndian.Uint32(b[20:24]))
		dur = binary.BigEndian.Uint64(b[24:32])
	} else {
		scale = uint64(binary.BigEndian.Uint32(b[12:16]))
		dur = uint64(binary.BigEndian.Uint32(b[16:20]))
	}
	if scale == 0 {
		return 0
	}
	return float64(dur) / float64(scale)
}

// findBox returns the offset and size of the first box named typ between from and to.
func findBox(r io.ReadSeeker, from, to int64, typ string) (int64, int64) {
	for off := from; off+8 <= to; {
		h := readAt(r, off, 16)
		if len(h) < 8 {
			return -1, 0
		}
		n := int64(binary.BigEndian.Uint32(h[:4]))
		if n == 1 && len(h) == 16 {
			n = int64(binary.BigEndian.Uint64(h[8:16]))
		} else if n == 0 {
			n = to - off
		}
		if n < 8 {
			return -1, 0
		}
		if string(h[4:8]) == typ {
			return off, n
		}
		off += n
	}
	return -1, 0
}

// ---- wav ----

func wavDuration(r io.ReadSeeker) float64 {
	h := readAt(r, 0, 12)
	if len(h) < 12 || string(h[:4]) != "RIFF" || string(h[8:12]) != "WAVE" {
		return 0
	}
	var byteRate uint32
	for off := int64(12); off < 1<<20; {
		c := readAt(r, off, 16)
		if len(c) < 8 {
			return 0
		}
		n := int64(binary.LittleEndian.Uint32(c[4:8]))
		switch string(c[:4]) {
		case "fmt ": // format(2) channels(2) sampleRate(4) byteRate(4) …
			if b := readAt(r, off+8, 12); len(b) == 12 {
				byteRate = binary.LittleEndian.Uint32(b[8:12])
			}
		case "data":
			if byteRate == 0 {
				return 0
			}
			return float64(n) / float64(byteRate)
		}
		off += 8 + n + n%2
	}
	return 0
}

// ---- ogg (vorbis / opus) ----

func oggDuration(r io.ReadSeeker, size int64) float64 {
	head := readAt(r, 0, 4096)
	if len(head) < 64 || string(head[:4]) != "OggS" {
		return 0
	}
	rate, preSkip := 0, 0
	if i := bytes.Index(head, []byte("\x01vorbis")); i >= 0 && i+16 <= len(head) {
		rate = int(binary.LittleEndian.Uint32(head[i+12 : i+16]))
	} else if i := bytes.Index(head, []byte("OpusHead")); i >= 0 && i+12 <= len(head) {
		rate, preSkip = 48000, int(binary.LittleEndian.Uint16(head[i+10:i+12]))
	}
	if rate == 0 {
		return 0
	}
	tailLen := int64(64 << 10)
	if tailLen > size {
		tailLen = size
	}
	tail := readAt(r, size-tailLen, int(tailLen))
	// The last real page: "OggS", stream version 0, and a granule position that is set.
	for end := len(tail); ; {
		i := bytes.LastIndex(tail[:end], []byte("OggS"))
		if i < 0 {
			return 0
		}
		end = i
		if i+27 > len(tail) || tail[i+4] != 0 {
			continue
		}
		granule := int64(binary.LittleEndian.Uint64(tail[i+6 : i+14]))
		if granule <= 0 {
			continue
		}
		return float64(granule-int64(preSkip)) / float64(rate)
	}
}

// audioExts are the files a scan picks up.
var audioExts = map[string]bool{"mp3": true, "flac": true, "m4a": true, "aac": true, "ogg": true, "opus": true, "wav": true}

// IsAudioExt reports whether name has an extension the library scans.
func IsAudioExt(ext string) bool { return audioExts[strings.ToLower(ext)] }
