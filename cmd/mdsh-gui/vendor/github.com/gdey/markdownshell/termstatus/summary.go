package termstatus

import "strconv"

// Root is the record that stands for the whole program: the one with no
// id, else the first. The zero Report when there are none.
func Root(recs []Report) Report {
	for _, r := range recs {
		if r.ID == "" {
			return r
		}
	}
	if len(recs) > 0 {
		return recs[0]
	}
	return Report{}
}

// Summary says what a program reports, in words: "working 42%
// building", "waiting: permission Apply?", "✗ failed", "✓ done", with
// its app first when it names one. "" with nothing reported. The words
// come from Parse, so they hold no control characters.
func Summary(recs []Report) string {
	r := Root(recs)
	var s string
	switch r.State {
	case Working:
		s = "working"
		if r.Progress >= 0 {
			s += " " + strconv.Itoa(r.Progress) + "%"
		}
	case Blocked:
		s = "waiting"
		if r.Kind != "" {
			s += ": " + string(r.Kind)
		}
	case Error:
		s = "✗ failed"
	case Done:
		s = "✓ done"
	case Idle:
		s = "idle"
	default:
		return ""
	}
	if r.App != "" {
		s = r.App + " " + s
	}
	if r.Msg != "" {
		s += " " + r.Msg
	}
	return s
}
