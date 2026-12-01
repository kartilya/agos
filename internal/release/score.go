package release

// Extras are the chosen "worth more" options of a followed show.
type Extras struct {
	HDR      bool `json:"hdr"`
	Remux    bool `json:"remux"`
	Surround bool `json:"surround"`
}

var resScore = map[string]int{"2160p": 4000, "1080p": 3000, "720p": 2000, "480p": 1000}
var hdrScore = map[string]int{"DV.HDR": 400, "HDR": 300, "DV": 200}
var hdrOrder = map[string]int{"DV.HDR": 3, "HDR": 2, "DV": 1}
var formatScore = map[string]int{"BluRay": 100, "WEB-DL": 80, "WEBRip": 60, "HDTV": 40}
var sourceScore = map[string]int{"AMZN": 15, "MA": 12, "IT": 10}

// within is everything in the score except the resolution step.
func within(r Release) int {
	n := hdrScore[r.HDR]
	if r.Remux {
		n += 200
	}
	if r.Repack {
		n += 50
	}
	if f, ok := formatScore[r.Format]; ok {
		n += f
	} else {
		n += 5
	}
	if s, ok := sourceScore[r.Source]; ok {
		n += s
	} else {
		n += 5
	}
	return n
}

// Score ranks copies by quality: resolution dominates, then HDR, remux, format,
// repack and source. No file-size term.
func Score(r Release) int { return resScore[r.Resolution] + within(r) }

// Rank is Score plus the chosen extras. The extras only order copies inside one
// resolution: what a copy earns beyond its resolution step is capped below one
// step (1000), so no combination lifts it over the next resolution.
func Rank(r Release, x Extras) int {
	w := within(r)
	if x.HDR && hdrOrder[r.HDR] > 0 {
		w += 500
	}
	if x.Remux && r.Remux {
		w += 250
	}
	if x.Surround && r.Surround {
		w += 25
	}
	if w > 999 {
		w = 999
	}
	return resScore[r.Resolution] + w
}

// RealStepUp reports whether b is a real improvement on a: a higher
// resolution, or the same resolution with better HDR or a remux.
func RealStepUp(a, b Release) bool {
	if resScore[b.Resolution] != resScore[a.Resolution] {
		return resScore[b.Resolution] > resScore[a.Resolution]
	}
	return hdrOrder[b.HDR] > hdrOrder[a.HDR] || b.Remux && !a.Remux
}
