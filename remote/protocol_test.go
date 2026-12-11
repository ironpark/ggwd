// Copyright 2026 The ggwd Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package remote

import (
	"image"
	"math"
	"reflect"
	"testing"
)

var messages = []Message{
	&Welcome{Version: Version, Driver: []byte{1, 2, 3}},
	&Hello{Version: Version, PID: 4242},
	&OpenWindow{
		WindowID: 1, Identity: "main", MonitorID: "mon-1",
		Title: "héllo", Width: 640, Height: 480.5,
		PositionSet: true, X: 100, Y: 50.5,
		Resizable: true, MinWidth: -1, MinHeight: 100, MaxWidth: 2000, MaxHeight: -1,
		Decorated: true, Floating: true, Hidden: true, Maximized: true, Unfocused: true, MousePassthrough: true,
		TitlebarHidden: true, TrafficLightsSet: true, TrafficLightsX: 14, TrafficLightsY: 16,
		Transparent: true,
	},
	&UpdateWindow{
		WindowID: 2,
		Options: OpenWindow{
			WindowID: 2, Title: "updated", Width: 400, Height: 300, Resizable: true, Decorated: true,
		},
	},
	&CloseWindow{WindowID: 2},
	&Monitors{
		Monitors: []Monitor{
			{ID: "mon-1", Name: "Built-in", X: 0, Y: 0, Width: 1512, Height: 982, WorkX: 0, WorkY: 38, WorkWidth: 1512, WorkHeight: 900, Scale: 2, RefreshRate: 120},
			{ID: "mon-2", Name: "External", X: 1512, Y: -100, Width: 2560, Height: 1440, WorkX: 0, WorkY: 25, WorkWidth: 2560, WorkHeight: 1415, Scale: 1, RefreshRate: 60},
		},
		WindowMonitors: []WindowMonitor{{WindowID: 1, MonitorID: "mon-1"}, {WindowID: 2, MonitorID: "mon-2"}},
	},
	&Monitors{},
	&SystemColorMode{Mode: 2},
	&WindowRequest{WindowID: 1, Request: RequestStartDrag},
	&WindowRequest{WindowID: 2, Request: RequestFullscreenEnter},
	&TextInput{WindowID: 1, Enabled: true, X: 10, Y: 20.5, Width: 1, Height: 18, Before: "안녕", After: "하세요"},
	&TextInput{WindowID: 1, Enabled: true, X: 10, Y: 20.5, Width: 1, Height: 18, Before: "ab", After: "cd", Ordered: true, ResetCounter: 3, ResetUpToSeq: 2, HasContextSeq: true, ContextSeq: 2},
	&Input{WindowID: 1, Seq: 8, Kind: InputComposition, Text: "한", Start: 0, End: 3, HasReplacement: true, ReplStart: -3, ReplEnd: 0, ReplacedText: "하", IMESeq: 4},
	&Input{WindowID: 1, Seq: 9, Kind: InputText, Text: "한", HasReplacement: true, Start: 0, End: 3, ReplacedText: "하", Passthrough: true, IMESeq: 5},
	&Input{WindowID: 1, Seq: 10, Kind: InputKey, Key: 65, Pressed: true, ConsumedByIME: true, IMEInputSource: true},
	&Input{WindowID: 2, Seq: 11, Kind: InputDrop, X: 5, Y: 6, Paths: []string{"/tmp/a b", "/tmp/c"}},
	&Config{WindowID: 1, Width: 640, Height: 480, PixelWidth: 1280, PixelHeight: 960, Scale: 2, X: 40, Y: 80, Focused: true, Visible: true, State: 2, ColorMode: 2, MonitorID: "mon-1", MonitorWidth: 1512, MonitorHeight: 982, RefreshRate: 120},
	&Input{WindowID: 1, Seq: 7, Kind: InputScroll, X: 1.5, Y: -2, Line: 40, Button: 2, Key: 34, Pressed: true, Repeat: true, Entered: true, Precise: true, Mods: ModShift | ModMeta, Phase: 3, Text: "가"},
	&Close{WindowID: 2},
	&Ack{Seq: 1 << 40},
	&Pixels{Seq: 3, Err: "no", Pixels: [][]byte{{1, 2}, {}, {3}}},
	&SetTitle{WindowID: 1, Title: "t"},
	&SetCursor{WindowID: 1, Shape: 3, Mode: 1},
	&SharedMemory{Size: 1 << 22},
	&SharedMemory{Size: 1 << 22, Name: `Local\ggwd-remote-0123`},
	&Batch{Seq: 9, InputSeq: 8, Present: true, Offset: 16, Length: 1000},
	&Batch{Seq: 10, Read: &ReadRequest{Image: 5, Regions: []image.Rectangle{image.Rect(1, 2, 3, 4), image.Rect(-1, 0, 5, 9)}}},
	&Idle{InputSeq: 11},
	&Closed{WindowID: 1},
	&ClipboardRequest{Seq: 3},
	&ClipboardText{Seq: 3, Text: "복사\n", OK: true},
	&ClipboardText{Seq: 4},
	&SetClipboard{Text: "붙여넣기"},
	&SetSize{WindowID: 1, Width: 1024, Height: 768.5},
	&SetPosition{WindowID: 1, MonitorID: "mon-2", X: -12, Y: 34.5},
	&SetIcon{WindowID: 1, Icons: [][]byte{{0x89, 'P', 'N', 'G'}, {1, 2, 3}}},
	&SetIcon{WindowID: 2},
	&SetColorMode{Mode: 2},
	&SetDockIcon{Visible: true},
	&SetDockIcon{Visible: false},
	&SetMenu{Items: []MenuItem{
		{
			Title: "File",
			Items: []MenuItem{
				{Title: "New", ID: 1, Key: "n", Cmd: true, Enabled: true},
				{Separator: true},
				{Title: "Sub", Items: []MenuItem{
					{Title: "Deep", ID: 2, Key: "d", Cmd: true, Shift: true, Alt: true, Ctrl: true, Enabled: false, Checked: true},
				}},
			},
		},
	}},
	&SetMenu{},
	&UpdateMenuItem{ID: 7, SetEnabled: true, Enabled: false, SetChecked: true, Checked: true},
	&MenuSelected{ID: 7},
	&AppEvent{Kind: AppEventQuit},
	&AppEvent{Kind: AppEventReopen},
	&SetTray{
		Key:      1,
		Icon:     []byte{0x89, 'P', 'N', 'G'},
		Template: true,
		Title:    "App",
		Tooltip:  "Running",
		Menu: []MenuItem{
			{Title: "Show", ID: 10, Enabled: true},
			{Separator: true},
			{Title: "Quit", ID: 11, Enabled: true, Checked: true},
		},
		ClickID: 0,
	},
	&SetTray{Key: 2, Title: "Click", ClickID: 12},
	&RemoveTray{Key: 1},
}

func TestRoundTrip(t *testing.T) {
	for _, m := range messages {
		b := Encode(m)
		got, err := Decode(b[4:])
		if err != nil {
			t.Fatalf("%T: %v", m, err)
		}
		if p, ok := m.(*Pixels); ok {
			// An empty array decodes as nil.
			want := *p
			want.Pixels = [][]byte{{1, 2}, nil, {3}}
			m = &want
		}
		if !reflect.DeepEqual(got, m) {
			t.Errorf("%T: got %+v, want %+v", m, got, m)
		}
	}
}

func TestDecodeRejects(t *testing.T) {
	for _, m := range messages {
		b := Encode(m)[4:]
		for n := 1; n < len(b); n++ {
			if _, err := Decode(b[:n]); err == nil {
				t.Errorf("%T cut to %d of %d bytes decoded", m, n, len(b))
			}
		}
		if _, err := Decode(append(b, 0)); err == nil {
			t.Errorf("%T with a byte past its end decoded", m)
		}
	}
	if _, err := Decode([]byte{200}); err == nil {
		t.Error("an unknown type decoded")
	}
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		if _, err := Decode(Encode(&TextInput{Width: v})[4:]); err == nil {
			t.Errorf("a float of %v decoded", v)
		}
		if _, err := Decode(Encode(&SetSize{Width: v})[4:]); err == nil {
			t.Errorf("SetSize float of %v decoded", v)
		}
		if _, err := Decode(Encode(&SetPosition{X: v})[4:]); err == nil {
			t.Errorf("SetPosition float of %v decoded", v)
		}
	}
	// Deeply nested menus beyond maxMenuDepth must be rejected.
	deep := MenuItem{Title: "leaf"}
	for range maxMenuDepth + 2 {
		deep = MenuItem{Title: "n", Items: []MenuItem{deep}}
	}
	if _, err := Decode(Encode(&SetMenu{Items: []MenuItem{deep}})[4:]); err == nil {
		t.Error("overly deep menu decoded")
	}
	if _, err := Decode(Encode(&SetTray{Key: 1, Menu: []MenuItem{deep}})[4:]); err == nil {
		t.Error("overly deep tray menu decoded")
	}
}

func TestVersion7CompatibilityRoundTrip(t *testing.T) {
	v7Msgs := []Message{
		&TextInput{WindowID: 1, Enabled: true, X: 10, Y: 20.5, Width: 1, Height: 18, Before: "안녕", After: "하세요"},
		&Input{WindowID: 1, Seq: 8, Kind: InputComposition, Text: "한", Start: 0, End: 3},
		&Input{WindowID: 1, Seq: 9, Kind: InputText, Text: "한", HasReplacement: true, Start: 0, End: 3, Passthrough: true},
		&Input{WindowID: 1, Seq: 10, Kind: InputKey, Key: 65, Pressed: true},
	}
	for _, m := range v7Msgs {
		b := EncodeVersion(m, MinVersion)
		got, err := DecodeVersion(b[4:], MinVersion)
		if err != nil {
			t.Fatalf("v7 %T: %v", m, err)
		}
		if !reflect.DeepEqual(got, m) {
			t.Errorf("v7 %T: got %+v, want %+v", m, got, m)
		}
	}

	// Non-zero v8 fields encoded at MinVersion are cleanly omitted and decode as zero without frame error.
	v8Input := &Input{
		WindowID: 1, Seq: 11, Kind: InputText, Text: "한",
		HasReplacement: true, Start: -3, End: 0, Passthrough: true,
		ConsumedByIME: true, IMEInputSource: true, ReplacedText: "하", IMESeq: 5,
	}
	wantDropped := &Input{
		WindowID: 1, Seq: 11, Kind: InputText, Text: "한",
		HasReplacement: true, Start: -3, End: 0, Passthrough: true,
	}
	b := EncodeVersion(v8Input, MinVersion)
	got, err := DecodeVersion(b[4:], MinVersion)
	if err != nil {
		t.Fatalf("v7 drop v8 fields: %v", err)
	}
	if !reflect.DeepEqual(got, wantDropped) {
		t.Errorf("v7 drop v8 fields: got %+v, want %+v", got, wantDropped)
	}
}

func FuzzDecode(f *testing.F) {
	for _, m := range messages {
		f.Add(Encode(m)[4:])
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		m, err := Decode(b)
		if err != nil {
			return
		}
		// What decodes encodes back to a frame that decodes the same.
		again, err := Decode(Encode(m)[4:])
		if err != nil || !reflect.DeepEqual(again, m) {
			t.Errorf("%T does not survive a round trip: %v", m, err)
		}
	})
}
