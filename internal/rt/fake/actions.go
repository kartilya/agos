package fake

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"getagos.app/agos/internal/torrentfile"
)

// copyScript is the sh -c text Agos's CopyTree sends; a test in package rt
// checks the two stay equal.
const copyScript = `cp -a -- "$1" "$2" && : > "$3"`

var errNoTorrent = errors.New("invalid parameters: info-hash not found")

// action answers the commands that change or inspect one torrent, the load.*
// family, the settings Agos reads, the f/p/t multicalls and execute.*. ok is
// false for a method the fake does not know.
func (s *Server) action(method string, args []any) (res any, ok bool, err error) {
	switch method {
	case "d.start", "d.stop", "d.close", "d.check_hash", "d.erase", "d.save_full_session":
		hash, err := oneHash(args)
		if err != nil {
			return nil, true, err
		}
		return int64(0), true, s.torrentAction(method, hash)
	case "d.directory":
		hash, err := oneHash(args)
		if err != nil {
			return nil, true, err
		}
		t, ok := s.Torrent(hash)
		if !ok {
			return nil, true, errNoTorrent
		}
		return t.Directory, true, nil
	case "d.hashing", "d.is_hash_checking", "d.chunks_hashed", "d.state":
		hash, err := oneHash(args)
		if err != nil {
			return nil, true, err
		}
		t, ok := s.Torrent(hash)
		if !ok {
			return nil, true, errNoTorrent
		}
		// The fake's check is queued and never runs: no piece is read.
		switch method {
		case "d.hashing":
			return b2i(t.Hashing), true, nil
		case "d.state":
			return b2i(t.Wanted), true, nil
		}
		return int64(0), true, nil
	case "d.custom1.set":
		hash, label, err := hashAndString(args)
		if err != nil {
			return nil, true, err
		}
		return int64(0), true, s.mutate(hash, func(t *T) { t.Custom["1"] = label })
	case "d.custom", "d.custom1":
		var hash, key string
		if method == "d.custom1" {
			h, err := oneHash(args)
			if err != nil {
				return nil, true, err
			}
			hash, key = h, "1"
		} else {
			h, k, err := hashAndString(args)
			if err != nil {
				return nil, true, err
			}
			hash, key = h, k
		}
		t, found := s.Torrent(hash)
		if !found {
			return nil, true, errNoTorrent
		}
		return t.Custom[key], true, nil
	case "d.custom.set":
		if len(args) != 3 {
			return nil, true, errors.New("want (hash, key, value)")
		}
		hash, _ := args[0].(string)
		key, _ := args[1].(string)
		val, _ := args[2].(string)
		return int64(0), true, s.mutate(hash, func(t *T) { t.Custom[key] = val })
	case "d.directory.set":
		hash, dir, err := hashAndString(args)
		if err != nil {
			return nil, true, err
		}
		// Like rtorrent, a multi-file torrent's own folder goes under the
		// directory it is given, and the base path follows the directory.
		return int64(0), true, s.mutateE(hash, func(t *T) error {
			// Real rtorrent (0.15.5 and 0.16.28) does not refuse an open
			// download: it stops and closes it. d.base_path keeps its old
			// value until the next open.
			t.Open, t.Active = false, false // t.Wanted stays as it was
			if t.Multi {
				t.Directory = strings.TrimSuffix(dir, "/") + "/" + t.Name
				t.BasePath = t.Directory
			} else {
				t.Directory = dir
				t.BasePath = strings.TrimSuffix(dir, "/") + "/" + t.Name
			}
			return nil
		})
	case "d.custom2", "d.is_private", "d.creation_date", "d.down.total", "d.loaded_file":
		hash, err := oneHash(args)
		if err != nil {
			return nil, true, err
		}
		var out any
		err = s.mutate(hash, func(t *T) {
			switch method {
			case "d.custom2":
				out = t.Custom["2"]
			case "d.is_private":
				out = b2i(t.Private)
			case "d.creation_date":
				out = t.Created
			case "d.down.total":
				out = t.DownTotal
			default:
				out = t.LoadedFile
			}
		})
		return out, true, err
	case "d.message":
		hash, err := oneHash(args)
		if err != nil {
			return nil, true, err
		}
		var msg string
		err = s.mutate(hash, func(t *T) { msg = t.Message })
		return msg, true, err
	case "load.raw", "load.raw_start", "load.normal", "load.start":
		return int64(0), true, s.load(method, args)
	case "system.pid":
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.pid + 4000, true, nil
	case "throttle.global_down.max_rate", "throttle.global_up.max_rate":
		s.mu.Lock()
		defer s.mu.Unlock()
		if method == "throttle.global_down.max_rate" {
			return s.downLimit, true, nil
		}
		return s.upLimit, true, nil
	case "throttle.global_down.max_rate.set_kb", "throttle.global_up.max_rate.set_kb":
		if len(args) != 2 || args[0] != "" {
			return nil, true, errors.New("want (\"\", value)")
		}
		n, isInt := args[1].(int64)
		if !isInt {
			return nil, true, fmt.Errorf("value is %T, want integer", args[1])
		}
		if n < 0 || n > 1<<20 {
			return nil, true, errors.New("Throttle value out of range.")
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if method == "throttle.global_down.max_rate.set_kb" {
			s.downLimit = n * 1024
		} else {
			s.upLimit = n * 1024
		}
		return int64(0), true, nil
	case "network.xmlrpc.size_limit":
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.xmlLimit, true, nil
	case "network.xmlrpc.size_limit.set":
		if len(args) != 2 || args[0] != "" {
			return nil, true, errors.New("want (\"\", value)")
		}
		n, isInt := args[1].(int64)
		if !isInt {
			return nil, true, fmt.Errorf("value is %T, want integer", args[1])
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.xmlCap > 0 && n > s.xmlCap {
			return nil, true, errors.New("XMLRPC size limit cannot exceed the SCGI content size limit.")
		}
		s.xmlLimit = n
		return int64(0), true, nil
	case "session.path":
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.sessionPath, true, nil
	case "directory.default":
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.defaultDir, true, nil
	case "f.multicall", "p.multicall", "t.multicall":
		res, err = s.detail(method, args)
		return res, true, err
	case "d.tracker_announce":
		hash, err := oneHash(args)
		if err != nil {
			return nil, true, err
		}
		return int64(0), true, s.mutate(hash, func(t *T) { t.Announces++ })
	case "t.is_enabled.set":
		hash, i, v, err := itemAndInt(args, "t")
		if err != nil {
			return nil, true, err
		}
		return int64(0), true, s.mutateE(hash, func(t *T) error {
			if i >= len(t.TrackerList) {
				return errors.New("Index out-of-bounds.")
			}
			t.TrackerList = slices.Clone(t.TrackerList)
			t.TrackerList[i].Enabled = v != 0
			return nil
		})
	case "f.priority.set":
		hash, i, v, err := itemAndInt(args, "f")
		if err != nil {
			return nil, true, err
		}
		return int64(0), true, s.mutateE(hash, func(t *T) error {
			if i >= len(t.FileList) {
				return errors.New("Index out-of-bounds.")
			}
			if v < 0 || v > 2 {
				return errors.New("Invalid value.")
			}
			t.FileList = slices.Clone(t.FileList)
			t.FileList[i].Priority = int(v)
			return nil
		})
	case "d.update_priorities":
		hash, err := oneHash(args)
		if err != nil {
			return nil, true, err
		}
		return int64(0), true, s.mutate(hash, func(t *T) { t.PriorityUpdates++ })
	case "d.tracker.insert":
		if len(args) != 3 {
			return nil, true, fmt.Errorf("want 3 arguments, got %d", len(args))
		}
		hash, ok1 := args[0].(string)
		_, ok2 := args[1].(int64)
		url, ok3 := args[2].(string)
		if !ok1 || !ok2 || !ok3 {
			return nil, true, fmt.Errorf("arguments are %T, %T, %T, want string, integer, string", args[0], args[1], args[2])
		}
		return int64(0), true, s.mutate(hash, func(t *T) {
			t.TrackerList = append(slices.Clone(t.TrackerList), Tracker{URL: url, Enabled: true})
		})
	case "execute.throw", "execute.capture", "execute.capture_nothrow", "execute.throw.bg":
		res, err = s.execute(method, args)
		return res, true, err
	}
	return nil, false, nil
}

func oneHash(args []any) (string, error) {
	if len(args) != 1 {
		return "", fmt.Errorf("want 1 argument, got %d", len(args))
	}
	h, ok := args[0].(string)
	if !ok {
		return "", fmt.Errorf("hash is %T, want string", args[0])
	}
	return h, nil
}

// itemAndInt reads ("HASH:<kind><index>", integer), the shape of f.*.set and
// t.*.set.
func itemAndInt(args []any, kind string) (hash string, index int, v int64, err error) {
	if len(args) != 2 {
		return "", 0, 0, fmt.Errorf("want 2 arguments, got %d", len(args))
	}
	target, ok1 := args[0].(string)
	v, ok2 := args[1].(int64)
	if !ok1 || !ok2 {
		return "", 0, 0, fmt.Errorf("arguments are %T, %T, want string, integer", args[0], args[1])
	}
	hash, at, found := strings.Cut(target, ":"+kind)
	index, cerr := strconv.Atoi(at)
	if !found || cerr != nil || index < 0 {
		return "", 0, 0, fmt.Errorf("invalid parameters: %q is not HASH:%sN", target, kind)
	}
	return hash, index, v, nil
}

func hashAndString(args []any) (string, string, error) {
	if len(args) != 2 {
		return "", "", fmt.Errorf("want 2 arguments, got %d", len(args))
	}
	h, ok1 := args[0].(string)
	v, ok2 := args[1].(string)
	if !ok1 || !ok2 {
		return "", "", fmt.Errorf("arguments are %T, %T, want strings", args[0], args[1])
	}
	return h, v, nil
}

func (s *Server) mutate(hash string, fn func(*T)) error {
	return s.mutateE(hash, func(t *T) error { fn(t); return nil })
}

func (s *Server) mutateE(hash string, fn func(*T) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.index(hash)
	if i < 0 {
		return errNoTorrent
	}
	t := s.torrents[i]
	t.Custom = cloneMap(t.Custom)
	if err := fn(&t); err != nil {
		return err
	}
	s.torrents[i] = t
	return nil
}

func (s *Server) torrentAction(method, hash string) error {
	switch method {
	case "d.erase":
		s.mu.Lock()
		defer s.mu.Unlock()
		i := s.index(hash)
		if i < 0 {
			return errNoTorrent
		}
		s.torrents = append(s.torrents[:i], s.torrents[i+1:]...)
		return nil
	case "d.start":
		return s.mutate(hash, func(t *T) {
			if t.Wanted && !t.Open {
				return // already "started": rtorrent does nothing
			}
			t.Active, t.Open, t.Wanted, t.base = true, true, true, t.BasePath
		})
	case "d.stop":
		return s.mutate(hash, func(t *T) { t.Active, t.Wanted = false, false })
	case "d.check_hash":
		return s.mutate(hash, func(t *T) { t.Hashing = true })
	case "d.close":
		return s.mutate(hash, func(t *T) { t.Open = false })
	}
	return s.mutate(hash, func(*T) {}) // d.save_full_session
}

// load records a load.* call: (target "", payload, extra commands...).
func (s *Server) load(method string, args []any) error {
	if len(args) < 2 || args[0] != "" {
		return errors.New("want (\"\", payload, extras...)")
	}
	l := Load{Raw: strings.HasPrefix(method, "load.raw"), Start: strings.HasSuffix(method, "start")}
	if l.Raw {
		data, ok := args[1].([]byte)
		if !ok {
			return fmt.Errorf("payload is %T, want base64", args[1])
		}
		l.Data = data
	} else {
		uri, ok := args[1].(string)
		if !ok {
			return fmt.Errorf("uri is %T, want string", args[1])
		}
		l.URI = uri
	}
	for _, a := range args[2:] {
		e, ok := a.(string)
		if !ok {
			return fmt.Errorf("extra command is %T, want string", a)
		}
		l.Extras = append(l.Extras, e)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loads = append(s.loads, l)
	s.register(l)
	return nil
}

// register adds the torrent a load makes, as rtorrent does: with the label and
// marks its extra commands set, started if the call was a start.
func (s *Server) register(l Load) {
	var hash, name string
	var err error
	switch {
	case s.dropAll:
		return
	case l.Raw:
		if hash, name, err = torrentfile.InfoHash(l.Data); err != nil {
			return
		}
		if s.dropTrackerless && !torrentfile.HasTracker(l.Data) {
			return
		}
	default:
		if hash, err = torrentfile.ParseMagnet(l.URI); err != nil {
			return
		}
		name = torrentfile.MagnetName(l.URI)
		if s.dropTrackerless && !torrentfile.MagnetHasTracker(l.URI) {
			return
		}
	}
	if s.index(hash) >= 0 {
		return
	}
	t := T{Hash: hash, Name: name, Custom: map[string]string{}, Active: l.Start, Open: l.Start, Wanted: l.Start}
	if !s.ignoreExtras {
		for _, e := range l.Extras {
			switch {
			case strings.HasPrefix(e, "d.custom1.set="):
				t.Custom["1"] = unquote(strings.TrimPrefix(e, "d.custom1.set="))
			case strings.HasPrefix(e, "d.custom.set="):
				if k, v, ok := strings.Cut(strings.TrimPrefix(e, "d.custom.set="), ","); ok {
					t.Custom[k] = v
				}
			}
		}
	}
	s.torrents = append(s.torrents, t)
}

// unquote undoes the double quotes (and the \" and \\ escapes inside them)
// that rtorrent's command parser takes off a label.
func unquote(v string) string {
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		v = v[1 : len(v)-1]
		v = strings.ReplaceAll(v, `\"`, `"`)
		v = strings.ReplaceAll(v, `\\`, `\`)
	}
	return v
}

// detail answers f.multicall, p.multicall and t.multicall:
// (hash, "", field commands...).
func (s *Server) detail(method string, args []any) (any, error) {
	if len(args) < 2 || args[1] != "" {
		return nil, errors.New("want (hash, \"\", fields...)")
	}
	hash, ok := args[0].(string)
	if !ok {
		return nil, fmt.Errorf("hash is %T, want string", args[0])
	}
	fields := make([]string, 0, len(args)-2)
	for _, a := range args[2:] {
		f, ok := a.(string)
		if !ok {
			return nil, fmt.Errorf("field is %T, want string", a)
		}
		fields = append(fields, f)
	}
	t, found := s.Torrent(hash)
	if !found {
		return nil, errNoTorrent
	}
	var rows []any
	add := func(vals map[string]any) error {
		row := make([]any, len(fields))
		for i, f := range fields {
			v, ok := vals[f]
			if !ok {
				return fmt.Errorf("Command %q does not exist", f)
			}
			row[i] = v
		}
		rows = append(rows, row)
		return nil
	}
	rows = []any{}
	// f.multicall with a setter as its one field sets every file.
	if v, ok := strings.CutPrefix(strings.Join(fields, ","), "f.priority.set="); ok && method == "f.multicall" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 2 {
			return nil, errors.New("Invalid value.")
		}
		err = s.mutate(hash, func(t *T) {
			t.FileList = slices.Clone(t.FileList)
			for i := range t.FileList {
				t.FileList[i].Priority = n
				rows = append(rows, []any{int64(0)})
			}
		})
		return rows, err
	}
	switch method {
	case "f.multicall":
		for _, f := range t.FileList {
			if err := add(map[string]any{
				"f.path=": f.Path, "f.size_bytes=": f.Size, "f.size_chunks=": f.Size,
				"f.completed_chunks=": f.Done, "f.priority=": int64(f.Priority),
			}); err != nil {
				return nil, err
			}
		}
	case "p.multicall":
		for _, p := range t.PeerList {
			if err := add(map[string]any{
				"p.address=": p.Address, "p.client_version=": p.Client, "p.down_rate=": p.DownRate,
				"p.up_rate=": p.UpRate, "p.completed_percent=": int64(p.Progress),
				"p.is_encrypted=": b2i(p.Encrypted), "p.is_incoming=": b2i(p.Incoming),
			}); err != nil {
				return nil, err
			}
		}
	case "t.multicall":
		asksBusy := slices.Contains(fields, "t.is_busy=")
		for i, tr := range t.TrackerList {
			if err := add(map[string]any{
				"t.url=": tr.URL, "t.is_enabled=": b2i(tr.Enabled),
				"t.scrape_complete=": int64(tr.Seeders), "t.scrape_incomplete=": int64(tr.Leechers),
				"t.activity_time_last=": tr.LastAnnounce,
				"t.is_busy=":            b2i(tr.BusyPolls > 0), "t.latest_event=": tr.Event,
			}); err != nil {
				return nil, err
			}
			if asksBusy && tr.BusyPolls > 0 {
				_ = s.mutate(hash, func(t *T) { t.TrackerList[i].BusyPolls-- })
			}
		}
	}
	return rows, nil
}

// execute models execute.throw, execute.capture and execute.throw.bg for
// exactly the program and argument shapes Agos sends; anything else is a
// fault, so a helper that builds a shell string fails its test. Like rtorrent,
// execute.throw faults when the program exits non-zero.
func (s *Server) execute(method string, args []any) (any, error) {
	if len(args) < 2 || args[0] != "" {
		return nil, errors.New("want (\"\", program, args...)")
	}
	argv := make([]string, len(args)-1)
	for i, a := range args[1:] {
		v, ok := a.(string)
		if !ok {
			return nil, fmt.Errorf("argument %d is %T, want string", i, a)
		}
		argv[i] = v
	}
	unsupported := fmt.Errorf("fake: unsupported %s %q", method, argv)
	rest := func(prefix ...string) (string, string, bool) {
		if len(argv) < len(prefix) || !slices.Equal(argv[:len(prefix)], prefix) {
			return "", "", false
		}
		r := argv[len(prefix):]
		switch len(r) {
		case 1:
			return r[0], "", true
		case 2:
			return r[0], r[1], true
		}
		return "", "", false
	}
	fs := s.FS
	switch method {
	case "execute.capture_nothrow":
		// Returns the output whatever the exit code.
		if p, _, ok := rest("stat", "-c", "%n", "--"); ok && len(argv) == 5 {
			if fs.Exists(p) {
				return p + "\n", nil
			}
			return "", nil // stat prints nothing for a missing path
		}
	case "execute.capture":
		// Like rtorrent, faults when the program exits non-zero.
		if p, _, ok := rest("stat", "-c", "%d", "--"); ok && len(argv) == 5 {
			if fs.Exists(p) {
				return strconv.Itoa(fs.Dev(p)) + "\n", nil
			}
			return nil, fmt.Errorf("Bad return code: stat: cannot stat %q", p)
		}
		if len(argv) == 6 && slices.Equal(argv[:5], []string{"findmnt", "-n", "-o", "TARGET", "-T"}) {
			if fs.FindmntMissing() {
				return nil, errors.New("Bad return code: findmnt: command not found")
			}
			if p := argv[5]; fs.Exists(p) {
				// findmnt reads the mount table, so a bind mount of a directory on
				// the same disk as its parent shows as its own target (stat's %m
				// does not see it).
				return fs.MountPoint(p) + "\n", nil
			}
			return nil, fmt.Errorf("Bad return code: findmnt: no such path %q", argv[5])
		}
		if p, _, ok := rest("df", "-Pk", "--"); ok && len(argv) == 4 {
			return fs.df(p)
		}
		if len(argv) == 10 && slices.Equal(argv[2:], []string{"-type", "f", "-exec", "stat", "-c", "%s", "{}", "+"}) && argv[0] == "find" {
			sizes, found := fs.FileSizes(argv[1])
			if !found {
				return nil, fmt.Errorf("Bad return code: find: %q: No such file or directory", argv[1])
			}
			var b strings.Builder
			for _, n := range sizes {
				b.WriteString(strconv.FormatInt(n, 10) + "\n")
			}
			return b.String(), nil
		}
	case "execute.throw":
		if p, _, ok := rest("mkdir", "-p", "--"); ok && len(argv) == 4 {
			return int64(0), fs.MkdirAll(p)
		}
		if p, _, ok := rest("rm", "-rf", "--"); ok && len(argv) == 4 {
			if !fs.Exists(p) {
				return int64(0), nil
			}
			return int64(0), fs.Remove(p)
		}
		if src, dst, ok := rest("mv", "-nT", "--"); ok && len(argv) == 5 {
			fs.mu.Lock()
			hook := fs.mvHook
			fs.mu.Unlock()
			if hook != nil && hook(fs, src, dst) {
				return int64(0), nil
			}
			if !fs.Exists(src) {
				return nil, fmt.Errorf("mv: cannot stat %q", src)
			}
			if fs.Exists(dst) {
				return int64(0), nil // mv -n skips silently
			}
			if fs.Dev(parentOf(src)) != fs.Dev(parentOf(dst)) || fs.MountPoint(parentOf(src)) != fs.MountPoint(parentOf(dst)) {
				// Real mv would copy here (rename gives EXDEV), freezing rtorrent
				// for as long as the copy takes. The fake refuses instead, loudly.
				return nil, errors.New("mv: would copy across mount points; refused by the fake")
			}
			return int64(0), fs.Rename(src, dst)
		}
	case "execute.throw.bg":
		// The copy Agos sends: constant script text, every path its own
		// argument, and a marker written only if cp exits 0.
		if len(argv) == 7 && argv[0] == "sh" && argv[1] == "-c" && argv[2] == copyScript && argv[3] == "agos" {
			fs.startCopy(argv[4], argv[5], argv[6])
			return int64(0), nil
		}
	}
	return nil, unsupported
}

func parentOf(p string) string {
	if i := strings.LastIndex(clean(p), "/"); i > 0 {
		return clean(p)[:i]
	}
	return "/"
}
