//go:build contract

package contractqbit

import (
	"bytes"
	"crypto/sha1"
	"fmt"
	"math/rand/v2"
	"sort"
	"strconv"
	"strings"
)

// The tracker every test torrent names. The .invalid top-level domain never
// resolves, so no packet leaves the container.
const deadTracker = "http://tracker.invalid/announce"

const pieceLen = 256 << 10

// pfile is one file of a payload; rel is its path inside a multi-file
// torrent, and unused for a single-file one.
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

// newPayload makes data for a single-file or a two-file torrent of about size
// bytes, different from every other payload's.
func (b *box) newPayload(multi bool, size int) payload {
	n := b.unique()
	seed := uint64(n)*7919 + uint64(b.pid)
	if !multi {
		name := fmt.Sprintf("single-%d-%d.bin", b.pid, n)
		return payload{name: name, files: []pfile{{name, randBytes(seed, size)}}}
	}
	return payload{
		name: fmt.Sprintf("multi-%d-%d", b.pid, n), multi: true,
		files: []pfile{
			{"a.bin", randBytes(seed, size*3/5)},
			{"sub dir/b.bin", randBytes(seed+1, size*2/5)},
		},
	}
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
// info hash (upper-case hex, as Agos holds hashes). comment and private are
// written into the info dictionary or the file as asked.
func (p payload) torrent(announce, comment string, private bool) (file []byte, hash string) {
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
			for _, part := range strings.Split(f.rel, "/") {
				path = append(path, part)
			}
			list = append(list, map[string]any{"length": len(f.data), "path": path})
		}
		info["files"] = list
	} else {
		info["length"] = len(p.files[0].data)
	}
	if private {
		info["private"] = 1
	}
	top := map[string]any{"info": info}
	if announce != "" {
		top["announce"] = announce
	}
	if comment != "" {
		top["comment"] = comment
	}
	sum := sha1.Sum(bencode(info))
	return bencode(top), fmt.Sprintf("%X", sum)
}
