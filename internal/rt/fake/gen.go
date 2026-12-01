package fake

import (
	"fmt"
	"math/rand"
	"time"
)

// Where Generate puts things in the fake's file tree.
const (
	GenDownloads = "/data/downloads"
	GenLibrary   = "/data/library"
)

var (
	genAdj   = []string{"Quiet", "Amber", "Northern", "Hollow", "Silver", "Paper", "Distant", "Winter", "Glass", "Copper", "Lantern", "Salt", "Velvet", "Granite", "Maple", "Harbor"}
	genNoun  = []string{"Orchard", "Signal", "Archive", "Meridian", "Voyage", "Garden", "Compass", "Ledger", "Station", "Almanac", "Harvest", "Thread", "Island", "Engine", "Chorus", "Atlas"}
	genRes   = []string{"720p", "1080p", "2160p"}
	genLabel = []string{"TV", "TV", "TV", "Movies", "Movies", "Music", "Books", ""}
)

// Generate fills the server with count made-up torrents (names built from
// word lists, hashes from the seed) and the files of the finished ones, and
// leaves a few downloads that Tick makes progress. A few
// downloads are running, one is in error and one has just finished with no
// label; the rest are finished, most of them seeding. It makes the same
// torrents for the same seed.
func Generate(s *Server, count int, seed int64) {
	rng := rand.New(rand.NewSource(seed))
	now := time.Now().Unix()
	s.FS.Mount("/data", 1)
	s.FS.MkdirAll(GenDownloads)
	s.FS.MkdirAll(GenLibrary)
	s.FS.SetDisk("/data", 4_000_000_000, 1_500_000_000) // KiB: 4 TB, 1.5 TB free
	s.SetDefaultDir(GenDownloads)

	hash := func() string { return fmt.Sprintf("%016X%016X%08X", rng.Uint64(), rng.Uint64(), rng.Uint32()) }
	for i := 0; i < count; i++ {
		t := genTorrent(rng, i, now, hash())
		switch {
		case i < 8 && count >= 20: // downloading
			t.Complete, t.Active, t.Open, t.Wanted = false, true, true, true
			t.Size = (4 + int64(rng.Intn(20))) << 30
			t.Done = t.Size * int64(5+rng.Intn(60)) / 100
			t.DownRate = (2 + int64(rng.Intn(30))) << 20
			t.Peers = 8 + rng.Intn(40)
			t.Seeds = t.Peers * 2 / 3
			t.Finished, t.UpTotal, t.UpRate, t.Ratio = 0, 0, 0, 0
			t.Directory, t.BasePath = GenDownloads, GenDownloads+"/"+t.Name
			if t.Multi {
				t.Directory = t.BasePath
			}
			t.PeerList = genPeers(rng, 4, t.Done*100/t.Size)
		case i == 8 && count >= 20: // in error
			t.Active, t.Open, t.Wanted = true, true, true
			t.Message = `Tracker: [Failure reason "Unregistered torrent"]`
			t.UpRate, t.Peers = 0, 0
		case i == 9 && count >= 20: // finished just now, no label
			t.Custom["1"] = ""
			t.Finished = now - 90
			t.Active, t.Open, t.Wanted = true, true, true
			t.Directory = GenDownloads
			t.Multi = false
			t.BasePath = GenDownloads + "/" + t.Name
			t.FileList = []File{{Path: t.Name, Size: t.Size, Done: t.Size, Priority: 1}}
		}
		if t.Complete {
			s.FS.WriteFile(t.BasePath, 1)
		}
		s.Add(t)
	}
}

func genTorrent(rng *rand.Rand, i int, now int64, hash string) T {
	res := genRes[rng.Intn(len(genRes))]
	name := fmt.Sprintf("%s.%s.%s", genAdj[rng.Intn(len(genAdj))], genNoun[rng.Intn(len(genNoun))], res)
	multi := rng.Intn(100) < 15
	label := genLabel[rng.Intn(len(genLabel))]
	if multi {
		name = fmt.Sprintf("%s.S%02d.%s", name, 1+rng.Intn(9), res)
	} else if label == "Movies" || label == "" {
		name = fmt.Sprintf("%s.%d.%s", name, 1990+rng.Intn(36), res)
	}
	name = fmt.Sprintf("%s-%04d", name, i%10000) // unique enough to tell rows apart
	size := (1 + int64(rng.Intn(40))) << 29
	dir := fmt.Sprintf("%s/%s", GenLibrary, label)
	if label == "" {
		dir = GenDownloads
	}
	t := T{
		Hash: hash, Name: name, Custom: map[string]string{"1": label, "addtime": fmt.Sprint(now - int64(rng.Intn(400*86400)))},
		Directory: dir, Size: size, Done: size, Complete: true, Multi: multi,
		Finished: now - int64(rng.Intn(400*86400)), UpTotal: size * int64(rng.Intn(6)),
		TrackerList: []Tracker{{URL: "https://" + genTrackers[rng.Intn(len(genTrackers))] + "/announce", Enabled: true, Seeders: rng.Intn(900), Leechers: rng.Intn(60), LastAnnounce: now - int64(rng.Intn(3000))}},
	}
	t.Ratio = t.UpTotal * 1000 / size
	// What the About tab shows. No dice are thrown for it, so the rest of the
	// generated list is what it was.
	t.Private, t.Created, t.DownTotal = label != "", t.Finished-86400, size
	if t.Private {
		t.Custom["2"] = "VRS24mrker" + "https%3A%2F%2F" + t.TrackerList[0].URL[len("https://"):len(t.TrackerList[0].URL)-len("/announce")] + "%2Ftorrent%2F" + hash[:6]
	}
	if multi {
		t.BasePath = dir + "/" + name
		t.Directory = t.BasePath
		per := size / 3
		for k := 0; k < 3; k++ {
			t.FileList = append(t.FileList, File{Path: fmt.Sprintf("%s/part-%d.mkv", name, k+1), Size: per, Done: per, Priority: 1})
		}
	} else {
		t.BasePath = dir + "/" + name
		t.FileList = []File{{Path: name, Size: size, Done: size, Priority: 1}}
	}
	switch k := rng.Intn(100); {
	case k < 22: // seeding
		t.Active, t.Open, t.Wanted = true, true, true
		t.Peers = rng.Intn(6)
		if t.Peers > 0 {
			t.UpRate = int64(rng.Intn(400)) << 10
			t.PeerList = genPeers(rng, t.Peers, 100)
		}
	case k < 24: // checking its files
		t.Hashing = true
	}
	return t
}

func genPeers(rng *rand.Rand, n int, progress int64) []Peer {
	out := make([]Peer, n)
	for i := range out {
		out[i] = Peer{Address: fmt.Sprintf("198.51.100.%d:%d", 1+rng.Intn(250), 20000+rng.Intn(40000)),
			Client: "rTorrent 0.9.8", DownRate: int64(rng.Intn(2 << 20)), UpRate: int64(rng.Intn(256 << 10)), Progress: int(progress),
			Encrypted: i%3 != 0, Incoming: i%2 == 1}
	}
	return out
}

// Tick moves the made-up downloads along by dt: they gain bytes and finish
// when full, and the seeding torrents that have peers upload, so each poll
// sees realistic changes.
func Tick(s *Server, dt time.Duration) {
	secs := int64(dt / time.Second)
	if secs < 1 {
		secs = 1
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.torrents {
		t := &s.torrents[i]
		switch {
		case !t.Active || t.Size == 0:
		case !t.Complete && t.DownRate > 0:
			t.Done += t.DownRate * secs
			for k := range t.PeerList {
				t.PeerList[k].Progress = int(t.Done * 100 / t.Size)
			}
			if t.Done >= t.Size {
				t.Done, t.Complete, t.DownRate = t.Size, true, 0
				t.Finished = time.Now().Unix()
				s.FS.WriteFile(t.BasePath, 1)
			}
		case t.Complete && t.UpRate > 0:
			t.UpTotal += t.UpRate * secs
			t.Ratio = t.UpTotal * 1000 / t.Size
		}
	}
}

// genTrackers are the made-up trackers the generated torrents announce to,
// the first one most often.
var genTrackers = []string{"tracker.example", "tracker.example", "tracker.example", "tv.tracker.example", "films.example"}
