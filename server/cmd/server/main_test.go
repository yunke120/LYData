package main

import (
	"flag"
	"reflect"
	"testing"
)

// resetFlags 重新注册与本程序一致的 flag 集合，供 splitArgs 查类型。
func resetFlags() {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.String("data", "", "")
	fs.String("sheet", "", "")
	fs.String("web", "", "")
	fs.String("cache", "", "")
	fs.String("addr", "127.0.0.1:8770", "")
	fs.Int("max-points", 4000, "")
	fs.Int("warm", 8, "")
	fs.Bool("no-cache", false, "")
	fs.Bool("info", false, "")
	fs.Bool("version", false, "")
	fs.Bool("open", true, "")
	flag.CommandLine = fs
}

func TestSplitArgs(t *testing.T) {
	resetFlags()
	cases := []struct {
		name      string
		args      []string
		wantPos   []string
		wantFlags []string
	}{
		{
			name:      "只有位置参数",
			args:      []string{"./data"},
			wantPos:   []string{"./data"},
			wantFlags: nil,
		},
		{
			name:      "位置参数在前，布尔开关在后",
			args:      []string{"./data", "-info"},
			wantPos:   []string{"./data"},
			wantFlags: []string{"-info"},
		},
		{
			name:      "位置参数在前，带值开关在后",
			args:      []string{"./data", "-addr", ":8770"},
			wantPos:   []string{"./data"},
			wantFlags: []string{"-addr", ":8770"},
		},
		{
			name:      "开关在前，位置参数在后",
			args:      []string{"-info", "./data"},
			wantPos:   []string{"./data"},
			wantFlags: []string{"-info"},
		},
		{
			name:      "等号形式",
			args:      []string{"./data", "-addr=:8770", "-info"},
			wantPos:   []string{"./data"},
			wantFlags: []string{"-addr=:8770", "-info"},
		},
		{
			name:      "双横线形式",
			args:      []string{"--info", "./data", "--warm", "20"},
			wantPos:   []string{"./data"},
			wantFlags: []string{"--info", "--warm", "20"},
		},
		{
			name:      "纯开关",
			args:      []string{"-info", "-no-cache"},
			wantPos:   nil,
			wantFlags: []string{"-info", "-no-cache"},
		},
		{
			name:      "双横线之后全算位置参数",
			args:      []string{"--", "-info", "./data"},
			wantPos:   []string{"-info", "./data"},
			wantFlags: nil,
		},
		{
			name:      "布尔开关后不带值",
			args:      []string{"-open=false", "./data", "-info"},
			wantPos:   []string{"./data"},
			wantFlags: []string{"-open=false", "-info"},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			resetFlags()
			pos, flags, err := splitArgs(c.args)
			if err != nil {
				t.Fatalf("splitArgs(%v) 报错: %v", c.args, err)
			}
			if !reflect.DeepEqual(pos, c.wantPos) {
				t.Errorf("pos = %#v，期望 %#v", pos, c.wantPos)
			}
			if !reflect.DeepEqual(flags, c.wantFlags) {
				t.Errorf("flags = %#v，期望 %#v", flags, c.wantFlags)
			}
		})
	}
}

// TestSplitArgsRoundTrip 验证分离后 flag 仍能正确解析出值。
func TestSplitArgsRoundTrip(t *testing.T) {
	resetFlags()
	args := []string{"./data", "-addr", ":9000", "-warm", "20", "-info"}
	pos, flags, err := splitArgs(args)
	if err != nil {
		t.Fatal(err)
	}
	if err := flag.CommandLine.Parse(flags); err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if len(pos) != 1 || pos[0] != "./data" {
		t.Errorf("pos = %v", pos)
	}
	if got := flag.Lookup("addr").Value.String(); got != ":9000" {
		t.Errorf("addr = %q，期望 :9000", got)
	}
	if got := flag.Lookup("warm").Value.String(); got != "20" {
		t.Errorf("warm = %q，期望 20", got)
	}
	if got := flag.Lookup("info").Value.String(); got != "true" {
		t.Errorf("info = %q，期望 true", got)
	}
}
