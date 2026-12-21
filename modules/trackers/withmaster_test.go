package trackers

import "testing"

func TestWithMaster(t *testing.T) {
	local := []Release{{Ref: "a", Title: "A", Seeders: 5}}
	master := []syncRow{
		{Ref: "a", Title: "A (master)", Seeders: 50}, // the index holds it: its own stays
		{Ref: "b", Title: "B", Seeders: 9, Size: 1 << 30, Date: 1700000000, Magnet: "magnet:?xt=urn:btih:X&tr=http://t/announce.php?passkey=secret", Extra: `{"fl":"1"}`},
		{Ref: "", Title: "no ref"},
		{Ref: "c", Title: "C", Seeders: 1},
	}
	out := withMaster(local, master, 2)
	if len(out) != 2 || out[0].Ref != "b" || out[1].Ref != "a" || out[1].Title != "A" {
		t.Fatalf("got %+v", out)
	}
	b := out[0]
	if b.Size != 1<<30 || b.Date.Unix() != 1700000000 || b.Extra["fl"] != "1" {
		t.Fatalf("b: %+v", b)
	}
	if b.Magnet != bareMagnet(master[1].Magnet) {
		t.Fatalf("magnet kept its trackers: %q", b.Magnet)
	}
	if got := withMaster(local, nil, 10); len(got) != 1 {
		t.Fatalf("no master: %+v", got)
	}
}
