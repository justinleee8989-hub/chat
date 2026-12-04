package chat

import (
	"context"
	"net"
	"path/filepath"
	"strings"

	"github.com/lionsoul2014/ip2region/binding/golang/service"
	"github.com/openimsdk/tools/log"
)

// ipRegionSearchers is how many lookups of one IP version may run at once; each keeps an open file.
// A lookup runs once per new-device sign-in, so two are plenty.
const ipRegionSearchers = 2

// placeLocator names where an address is, or "".
type placeLocator interface {
	locate(ip string) string
}

// ipRegions holds one searcher per IP version, so a version whose file is missing or
// broken leaves the other one working; nil when that version is off.
type ipRegions struct{ v4, v6 *service.Ip2Region }

// openIPRegions opens the ip2region data files named in the config. A file that is not configured
// or not there turns that IP version off; with neither, there is no lookup and the place is left out.
func openIPRegions(ctx context.Context, configDir, v4, v6 string) *ipRegions {
	regions := &ipRegions{
		v4: openIPRegion(ctx, configDir, v4, service.NewV4Config, func(c *service.Config) (*service.Ip2Region, error) { return service.NewIp2Region(c, nil) }),
		v6: openIPRegion(ctx, configDir, v6, service.NewV6Config, func(c *service.Config) (*service.Ip2Region, error) { return service.NewIp2Region(nil, c) }),
	}
	if regions.v4 == nil && regions.v6 == nil {
		return nil
	}
	return regions
}

// openIPRegion opens one IP version's data file. A relative name is read from the config directory,
// made absolute so the log says which file it was, whatever directory the process runs in.
func openIPRegion(ctx context.Context, configDir, name string,
	config func(int, string, int) (*service.Config, error),
	start func(*service.Config) (*service.Ip2Region, error)) *service.Ip2Region {
	if name == "" {
		return nil
	}
	if !filepath.IsAbs(name) {
		name = filepath.Join(configDir, name)
	}
	if abs, err := filepath.Abs(name); err == nil {
		name = abs
	}
	c, err := config(service.VIndexCache, name, ipRegionSearchers)
	if err != nil {
		log.ZWarn(ctx, "ip region: data file missing or unreadable, places are off for it", err, "file", name)
		return nil
	}
	search, err := start(c)
	if err != nil {
		log.ZWarn(ctx, "ip region: not started, places are off for it", err, "file", name)
		return nil
	}
	log.ZInfo(ctx, "ip region: data file loaded", "file", name)
	return search
}

func (r *ipRegions) locate(ip string) string {
	parsed := net.ParseIP(ip)
	search := r.v6
	if parsed.To4() != nil {
		search = r.v4
	}
	if parsed == nil || search == nil {
		return ""
	}
	raw, err := search.Search(ip)
	if err != nil {
		return ""
	}
	return regionText(raw)
}

func (r *ipRegions) close() {
	for _, search := range []*service.Ip2Region{r.v4, r.v6} {
		if search != nil {
			search.Close()
		}
	}
}

// regionText turns an ip2region record, "中国|广东省|深圳市|电信|CN", into the place a person reads:
// "广东 深圳" in China, "United States Mountain View" elsewhere. Private and unknown addresses give "".
func regionText(raw string) string {
	part := strings.Split(raw, "|")
	for len(part) < 3 {
		part = append(part, "")
	}
	known := func(s string) string {
		s = strings.TrimSpace(s)
		if s == "0" || strings.EqualFold(s, "Reserved") {
			return ""
		}
		return s
	}
	country, province, city := known(part[0]), known(part[1]), known(part[2])
	if country == "" {
		return ""
	}
	if country == "中国" {
		province = trimSuffixes(province, "特别行政区", "维吾尔自治区", "壮族自治区", "回族自治区", "自治区", "省", "市")
		city = trimSuffixes(city, "市")
		if province == "" {
			return country
		}
		if city == "" || city == province {
			return province
		}
		return province + " " + city
	}
	if city == "" || city == country {
		return country
	}
	return country + " " + city
}

func trimSuffixes(s string, suffixes ...string) string {
	for _, suffix := range suffixes {
		if t := strings.TrimSuffix(s, suffix); t != s && t != "" {
			return t
		}
	}
	return s
}
