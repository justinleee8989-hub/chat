package admin

// These types participate in the authentication performed before E2EE handlers.
// Keep payloads out of both simplified and standard protobuf log formatting.

func (x *CreateTokenResp) tokenLogString() string {
	if x == nil {
		return "CreateTokenResp<nil>"
	}
	return "CreateTokenResp{redacted}"
}
func (x *CreateTokenResp) Format() any { return x.tokenLogString() }

func (x *ParseTokenReq) tokenLogString() string {
	if x == nil {
		return "ParseTokenReq<nil>"
	}
	return "ParseTokenReq{redacted}"
}
func (x *ParseTokenReq) Format() any { return x.tokenLogString() }

func (x *GetUserTokenResp) tokenLogString() string {
	if x == nil {
		return "GetUserTokenResp<nil>"
	}
	return "GetUserTokenResp{redacted}"
}
func (x *GetUserTokenResp) Format() any { return x.tokenLogString() }

func (x *ApproveTokenReq) tokenLogString() string {
	if x == nil {
		return "ApproveTokenReq<nil>"
	}
	return "ApproveTokenReq{redacted}"
}
func (x *ApproveTokenReq) Format() any { return x.tokenLogString() }
