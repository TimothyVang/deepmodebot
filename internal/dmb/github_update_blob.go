package dmb

import (
	"encoding/hex"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func ghuBlob(data []byte) string {
	bytesValue := []byte(nil)
	bytesValue = append(bytesValue, ("blob " + strconv.Itoa(len(data)) + "\x00")...)
	bytesValue = append(bytesValue, data...)
	return hex.EncodeToString(rt.SHA1(bytesValue))
}
