package think

import "testing"

func TestParseResponseRejectsNonCanonicalKeysAndDuplicates(t *testing.T) {
	bad := []string{
		`{"Schema":1,"Recommendation":"self","Confidence":0.5,"Reason":"other"}`,
		`{"schema":1,"recommendation":"self","confidence":0.5,"Reason":"other"}`,
		`{"schema":1,"schema":1,"recommendation":"self","confidence":0.5,"reason":"other"}`,
		`{"schema":1,"recommendation":"self","confidence":null,"reason":"other"}`,
		`{"schema":1,"recommendation":null,"confidence":0.5,"reason":"other"}`,
		`{"schema":1,"recommendation":"self","confidence":0.5,"reason":null}`,
		`{"schema":1,"recommendation":"self","confidence":0.5,"reason":"other","extra":1}`,
	}
	for i, s := range bad {
		if _, _, _, err := ParseResponse(s); err == nil {
			t.Fatalf("case %d accepted invalid response %q", i, s)
		}
	}
	rec, conf, reason, err := ParseResponse(`{"schema":1,"recommendation":"self","confidence":0.75,"reason":"idle_alignment"}`)
	if err != nil || rec != "self" || conf != 0.75 || reason != "idle_alignment" {
		t.Fatalf("valid response = %q %v %q %v", rec, conf, reason, err)
	}
}
