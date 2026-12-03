package imapi

import (
	"encoding/json"
	"math"
	"net/http"

	"github.com/openimsdk/tools/errs"
)

func decodeAPIResponse[T any](data []byte, status int) (*T, error) {
	var response baseApiResponse[T]
	if err := json.Unmarshal(data, &response); err != nil {
		return nil, errs.WrapMsg(err, string(data))
	}
	if response.ErrCode == nil || *response.ErrCode < 0 || uint64(*response.ErrCode) > math.MaxUint32 {
		return nil, errs.ErrInternalServer.WrapMsg("invalid OpenIM response code")
	}
	if *response.ErrCode != 0 {
		return nil, errs.NewCodeError(*response.ErrCode, response.ErrMsg).WithDetail(response.ErrDlt).Wrap()
	}
	if status < http.StatusOK || status >= http.StatusMultipleChoices {
		return nil, errs.ErrInternalServer.WrapMsg("invalid OpenIM response status")
	}
	// No-output operations may omit data. Readers of a typed payload must
	// reject nil rather than interpreting an absent body as an empty directory.
	return response.Data, nil
}
