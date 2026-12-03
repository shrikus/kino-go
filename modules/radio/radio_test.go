package radio

import "testing"

func TestParseRecord(t *testing.T) {
	body := []byte(`{"result":{"stations":[
		{"id":15016,"prefix":"record","title":"Record","tooltip":"Танцевальный","icon_fill_colored":"https://x.ru/c.png","icon_fill_white":"https://x.ru/r.png",
		 "stream_64":"https://h/rr64.aacp","stream_128":"https://h/rr96.aacp","stream_320":"https://h/rr96.aacp","stream_hls":"https://h/p.m3u8",
		 "genre":[{"id":1,"name":"HOUSE"},{"id":2,"name":"POP"}]},
		{"id":2,"prefix":"nostream","title":"Silent","stream_320":""}
	]}}`)
	list, err := parse(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("got %d stations", len(list))
	}
	s := list[0]
	if s.ID != "record" || s.Title != "Record" || s.Logo != "https://x.ru/r.png" || len(s.Genres) != 2 {
		t.Fatalf("station %+v", s)
	}
	if len(s.Streams) != 3 || s.Streams[0] != "https://h/rr96.aacp" || s.Streams[2] != "https://h/p.m3u8" {
		t.Fatalf("streams %v", s.Streams)
	}
}

func TestParsePlain(t *testing.T) {
	list, err := parse([]byte(`[{"name":"A","url":"http://a/stream","logo":"/x.png","genre":"rock, pop"},{"name":"B"}]`))
	if err != nil || len(list) != 1 || list[0].Logo != "" || len(list[0].Genres) != 2 || list[0].Streams[0] != "http://a/stream" {
		t.Fatalf("%v %+v", err, list)
	}
	if _, err := parse([]byte(`{"x":1}`)); err == nil {
		t.Fatal("no list: no error")
	}
}
