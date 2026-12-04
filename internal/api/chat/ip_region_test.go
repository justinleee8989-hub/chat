package chat

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestRegionText(t *testing.T) {
	for raw, want := range map[string]string{
		"中国|广东省|深圳市|电信|CN":                                     "广东 深圳",
		"中国|北京市|北京市|移动|CN":                                     "北京",
		"中国|广西壮族自治区|南宁市|联通|CN":                                 "广西 南宁",
		"中国|香港特别行政区|0|0|HK":                                    "香港",
		"中国|0|0|0|CN":                                          "中国",
		"United States|California|Mountain View|Google LLC|US": "United States Mountain View",
		"Australia|Queensland|0|0|AU":                          "Australia",
		"Reserved|Reserved|Reserved|0|0":                       "",
		"0|0|0|0|0":                                            "",
		"":                                                     "",
	} {
		if got := regionText(raw); got != want {
			t.Errorf("regionText(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestIPRegionsWithoutDataFiles(t *testing.T) {
	if openIPRegions(context.Background(), t.TempDir(), "ip2region/ip2region_v4.xdb", "") != nil {
		t.Fatal("a lookup started with no data file")
	}
}

// Runs against the real data files when they are in config/ip2region.
func TestIPRegionsWithDataFiles(t *testing.T) {
	dir, _ := filepath.Abs("../../../config")
	v4, v6 := "ip2region/ip2region_v4.xdb", "ip2region/ip2region_v6.xdb"
	if _, err := os.Stat(filepath.Join(dir, v4)); err != nil {
		t.Skip("no ip2region data in config/ip2region")
	}
	regions := openIPRegions(context.Background(), dir, v4, v6)
	if regions == nil {
		t.Fatal("lookup not started")
	}
	defer regions.close()
	for ip, want := range map[string]string{"202.96.134.133": "广东 深圳", "240e:3b7:3272:d8d0:db09:c067:8d59:539e": "广东 深圳", "172.20.0.1": "", "nope": ""} {
		if got := regions.locate(ip); got != want {
			t.Errorf("locate(%s) = %q, want %q", ip, got, want)
		}
	}
}

// A broken file turns off only its own IP version.
func TestIPRegionsKeepAWorkingVersion(t *testing.T) {
	config, _ := filepath.Abs("../../../config")
	v4 := filepath.Join(config, "ip2region/ip2region_v4.xdb")
	if _, err := os.Stat(v4); err != nil {
		t.Skip("no ip2region data in config/ip2region")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "broken_v6.xdb"), []byte("not an xdb file"), 0o600); err != nil {
		t.Fatal(err)
	}
	regions := openIPRegions(context.Background(), dir, v4, "broken_v6.xdb")
	if regions == nil || regions.v4 == nil || regions.v6 != nil {
		t.Fatalf("regions = %+v", regions)
	}
	defer regions.close()
	if got := regions.locate("202.96.134.133"); got != "广东 深圳" {
		t.Errorf("v4 = %q", got)
	}
	if got := regions.locate("240e:3b7:3272:d8d0:db09:c067:8d59:539e"); got != "" {
		t.Errorf("v6 = %q, want nothing", got)
	}
}
