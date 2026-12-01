//go:build contract

package contract

import (
	"bytes"
	"crypto/sha1"
	"fmt"
	"math/rand/v2"
	"sort"
	"strconv"
)

// pfile is one file of a payload; rel is its path inside a multi-file
// torrent, and the torrent's own name for a single-file one.
type pfile struct {
	rel  string
	data []byte
}

// payload is the data behind a torrent: a single file, or a folder of files.
type payload struct {
	name  string
	multi bool
	files []pfile
}

func (p payload) size() int64 {
	var n int64
	for _, f := range p.files {
		n += int64(len(f.data))
	}
	return n
}

const pieceLen = 256 << 10

// randBytes makes n bytes that differ per seed, so every torrent has its own
// hash and nothing in a test can match another test's data.
func randBytes(seed uint64, n int) []byte {
	r := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	b := make([]byte, n)
	for i := 0; i+8 <= n; i += 8 {
		v := r.Uint64()
		for j := 0; j < 8; j++ {
			b[i+j] = byte(v >> (8 * j))
		}
	}
	return b
}

// bencode encodes strings, ints, []any and map[string]any (keys sorted).
func bencode(v any) []byte {
	var b bytes.Buffer
	var enc func(any)
	enc = func(v any) {
		switch x := v.(type) {
		case string:
			b.WriteString(strconv.Itoa(len(x)) + ":" + x)
		case []byte:
			b.WriteString(strconv.Itoa(len(x)) + ":")
			b.Write(x)
		case int:
			b.WriteString("i" + strconv.Itoa(x) + "e")
		case int64:
			b.WriteString("i" + strconv.FormatInt(x, 10) + "e")
		case []any:
			b.WriteByte('l')
			for _, e := range x {
				enc(e)
			}
			b.WriteByte('e')
		case map[string]any:
			keys := make([]string, 0, len(x))
			for k := range x {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			b.WriteByte('d')
			for _, k := range keys {
				enc(k)
				enc(x[k])
			}
			b.WriteByte('e')
		default:
			panic(fmt.Sprintf("bencode: %T", v))
		}
	}
	enc(v)
	return b.Bytes()
}

// torrent builds the .torrent file for a payload and returns it with its
// info hash (upper-case hex, as rtorrent reports it). announce may be "":
// the torrent then has no tracker.
func (p payload) torrent(announce string) (file []byte, hash string) {
	var all bytes.Buffer
	for _, f := range p.files {
		all.Write(f.data)
	}
	var pieces bytes.Buffer
	for off := 0; off < all.Len(); off += pieceLen {
		end := min(off+pieceLen, all.Len())
		sum := sha1.Sum(all.Bytes()[off:end])
		pieces.Write(sum[:])
	}
	info := map[string]any{"name": p.name, "piece length": pieceLen, "pieces": pieces.Bytes()}
	if p.multi {
		var list []any
		for _, f := range p.files {
			var path []any
			for _, part := range splitSlash(f.rel) {
				path = append(path, part)
			}
			list = append(list, map[string]any{"length": len(f.data), "path": path})
		}
		info["files"] = list
	} else {
		info["length"] = len(p.files[0].data)
	}
	top := map[string]any{"info": info}
	if announce != "" {
		top["announce"] = announce
	}
	sum := sha1.Sum(bencode(info))
	return bencode(top), fmt.Sprintf("%X", sum)
}

func splitSlash(s string) []string {
	var out []string
	start := 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == '/' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return out
}
