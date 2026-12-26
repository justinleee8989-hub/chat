package protocol

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// This fake never runs protoc or a compiler. The real generators and the
// generated-message regression run separately in the serial validation window.
const fakeProtoc = `#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$*" >> "$CALLS"
case "$MODE:$*" in
  fail-go:*--go_out=*) exit 7 ;;
  fail-grpc:*--go-grpc_out=*) exit 8 ;;
esac
if [[ "$1" == '--go_out=./admin' ]]; then
  cat > admin/admin.pb.go <<'PROTO'
package admin
func (x *CreateTokenResp) String() string {
    return protoimpl.X.MessageStringOf(x)
}
func (x *ParseTokenReq) String() string {
    return protoimpl.X.MessageStringOf(x)
}
func (x *GetUserTokenResp) String() string {
    return protoimpl.X.MessageStringOf(x)
}
func (x *ApproveTokenReq) String() string {
    return protoimpl.X.MessageStringOf(x)
}
func (x *OtherSample) String() string {
    return protoimpl.X.MessageStringOf(x)
}
PROTO
  if [[ "$MODE" == 'unsafe-admin-template' ]]; then
    sed 's/(x /(y /; s/MessageStringOf(x)/MessageStringOf(y)/' admin/admin.pb.go > admin/changed.go
    mv admin/changed.go admin/admin.pb.go
  elif [[ "$MODE" == 'missing-admin-type' ]]; then
    sed '/^func (x \*ParseTokenReq)/,/^}/d' admin/admin.pb.go > admin/changed.go
    mv admin/changed.go admin/admin.pb.go
  fi
fi
if [[ "$1" == '--go_out=./chat' ]]; then
  cat > chat/chat.pb.go <<'PROTO'
package chat
type TagSample struct {
	Name  string            ` + "`" + `protobuf:"bytes,1,opt,name=name,proto3" json:"name,omitempty"` + "`" + `
	Count map[string]int64  ` + "`" + `protobuf:"bytes,2,rep,name=count,proto3" json:"count,omitempty" protobuf_key:"bytes,1,opt,name=key" protobuf_val:"varint,2,opt,name=value"` + "`" + `
}
func (x *E2EESample) String() string {
    return protoimpl.X.MessageStringOf(x)
}
func (x *OtherSample) String() string {
    return protoimpl.X.MessageStringOf(x)
}
PROTO
  if [[ "$MODE" == 'unsafe-template' ]]; then
    sed 's/(x /(y /; s/MessageStringOf(x)/MessageStringOf(y)/' chat/chat.pb.go > chat/changed.go
    mv chat/changed.go chat/chat.pb.go
  fi
fi
`

func TestProtocolGenerationFailsClosedAndKeepsE2EEFormattingSafe(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("protocol generator requires bash")
	}
	source, err := os.ReadFile("gen.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		mode     string
		calls    int
		succeeds bool
	}{
		{"success", 6, true}, {"fail-go", 1, false}, {"fail-grpc", 4, false}, {"unsafe-template", 6, false}, {"unsafe-admin-template", 6, false}, {"missing-admin-type", 6, false},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			root := t.TempDir()
			protocol := filepath.Join(root, "protocol")
			bin := filepath.Join(root, "bin")
			for _, path := range []string{bin, filepath.Join(protocol, "chat"), filepath.Join(protocol, "admin"), filepath.Join(protocol, "common")} {
				if err := os.MkdirAll(path, 0700); err != nil {
					t.Fatal(err)
				}
			}
			script := filepath.Join(protocol, "gen.sh")
			calls := filepath.Join(root, "calls")
			if err := os.WriteFile(script, source, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(bin, "protoc"), []byte(fakeProtoc), 0700); err != nil {
				t.Fatal(err)
			}
			command := exec.Command("bash", script)
			command.Dir = root // Resolves proto files from the script, not caller cwd.
			command.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "CALLS="+calls, "MODE="+tc.mode)
			_, runErr := command.CombinedOutput()
			if (runErr == nil) != tc.succeeds {
				t.Fatalf("unexpected generator status for %s", tc.mode)
			}
			raw, err := os.ReadFile(calls)
			if err != nil {
				t.Fatal(err)
			}
			if len(strings.Split(strings.TrimSpace(string(raw)), "\n")) != tc.calls {
				t.Fatal("generator continued after failure or skipped a target")
			}
			if !tc.succeeds {
				return
			}
			generated, err := os.ReadFile(filepath.Join(protocol, "chat", "chat.pb.go"))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Count(string(generated), "return e2eeLogString(x.ProtoReflect())") != 1 {
				t.Fatal("E2EE formatter was not replaced")
			}
			if strings.Count(string(generated), "return protoimpl.X.MessageStringOf(x)") != 1 {
				t.Fatal("unrelated protocol formatting changed")
			}
			// Map fields carry protobuf_key after the json tag; they must lose omitempty too.
			if strings.Contains(string(generated), "omitempty") || !strings.Contains(string(generated), `json:"count" protobuf_key`) {
				t.Fatal("generated JSON tags kept omitempty")
			}
			authGenerated, err := os.ReadFile(filepath.Join(protocol, "admin", "admin.pb.go"))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Count(string(authGenerated), "return x.tokenLogString()") != 4 || strings.Count(string(authGenerated), "return protoimpl.X.MessageStringOf(x)") != 1 {
				t.Fatal("token redaction was missing or changed unrelated admin messages")
			}
		})
	}
}
