# ip2region data

chat-api reads `ip2region_v4.xdb` and `ip2region_v6.xdb` from this folder (see `ipRegion` in
`../chat-api-chat.yml`) to show where a new device signs in from, e.g. "广东 深圳". They are kept
in git (about 11 MB and 37 MB), so an image built from the repository has them: the Dockerfile
copies `config/`. chat-api logs "ip region: data file loaded" for each file it opened. Without a
file it still starts and shows only the address for that IP version.

The data goes stale slowly; replace the files every few months from
https://github.com/lionsoul2014/ip2region/tree/master/data:

```bash
curl -fL -o ip2region_v4.xdb https://raw.githubusercontent.com/lionsoul2014/ip2region/master/data/ip2region_v4.xdb
curl -fL -o ip2region_v6.xdb https://raw.githubusercontent.com/lionsoul2014/ip2region/master/data/ip2region_v6.xdb
```

ip2region is Apache-2.0.
