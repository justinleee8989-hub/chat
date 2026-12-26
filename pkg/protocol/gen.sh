#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")"

PROTO_NAMES=(
    "admin"
    "chat"
    "common"
)

for name in "${PROTO_NAMES[@]}"; do
  if ! protoc --go_out=./${name} --go_opt=module=github.com/openimsdk/chat/pkg/protocol/${name} ${name}/${name}.proto; then
    echo "error processing ${name}.proto (go_out)" >&2
    exit 1
  fi
done

# generate go-grpc

for name in "${PROTO_NAMES[@]}"; do
  if ! protoc --go-grpc_out=./${name} --go-grpc_opt=module=github.com/openimsdk/chat/pkg/protocol/${name} ${name}/${name}.proto; then
    echo "error processing ${name}.proto (go-grpc_out)" >&2
    exit 1
  fi
done

if [ "$(uname -s)" == "Darwin" ]; then
    find . -type f -name '*.pb.go' -exec sed -i '' 's/json:"\([^",]*\),omitempty"/json:"\1"/g' {} +
else
    find . -type f -name '*.pb.go' -exec sed -i 's/json:"\([^",]*\),omitempty"/json:"\1"/g' {} +
fi

# Keep protobuf String formatting safe even when simplified logging is disabled.
sed '/^func (x \*E2EE.*) String() string {$/ {
  n
  s/return protoimpl.X.MessageStringOf(x)/return e2eeLogString(x.ProtoReflect())/
}' chat/chat.pb.go > chat/chat.pb.go.tmp && mv chat/chat.pb.go.tmp chat/chat.pb.go

# Do not accept a generator template change that bypasses the redaction patch.
awk '
/^func \(.* \*E2EE[^)]*\) String\(\) string[[:space:]]*\{/ {
    count++
    if ((getline) <= 0 || $0 !~ /return e2eeLogString\(/) { failed=1; exit 1 }
}
END { if (failed || count == 0) exit 1 }
' chat/chat.pb.go

# Authentication runs before the E2EE handler boundary. Token strings and map
# keys must not reach shared RPC loggers in either log simplification mode.
awk '
/^func \(x \*(CreateTokenResp|ParseTokenReq|GetUserTokenResp|ApproveTokenReq)\) String\(\) string \{$/ {
    name=$3
    gsub(/[()*]/, "", name)
    seen[name]++
    print
    if ((getline) <= 0 || $0 !~ /^[[:space:]]*return protoimpl\.X\.MessageStringOf\(x\)[[:space:]]*$/) { failed=1; exit 1 }
    print "\treturn x.tokenLogString()"
    next
}
{ print }
END {
    if (failed || seen["CreateTokenResp"] != 1 || seen["ParseTokenReq"] != 1 || seen["GetUserTokenResp"] != 1 || seen["ApproveTokenReq"] != 1) exit 1
}
' admin/admin.pb.go > admin/admin.pb.go.tmp
mv admin/admin.pb.go.tmp admin/admin.pb.go
