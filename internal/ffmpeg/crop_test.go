package ffmpeg

import "testing"

func TestCropParsing(t *testing.T) {
	log := "[Parsed_cropdetect_0 @ 0x1] x1:0 crop=1920:816:0:132\n[Parsed_cropdetect_0 @ 0x1] x1:0 crop=1920:800:0:140\n"
	c, ok := lastCrop(log)
	if !ok || c != (Crop{1920, 800, 0, 140}) {
		t.Fatalf("lastCrop = %+v %v", c, ok)
	}
	if _, ok := lastCrop("nothing"); ok {
		t.Error("no crop expected")
	}
	// a dark scene gives a tight crop; the union keeps the larger picture
	u := unionCrop([]Crop{{1920, 800, 0, 140}, {1920, 816, 0, 132}, {1900, 700, 10, 190}})
	if u != (Crop{1920, 816, 0, 132}) {
		t.Errorf("union = %+v", u)
	}
	if got := u.Filter(); got != "crop=1920:816:0:132" {
		t.Errorf("filter = %s", got)
	}
}
