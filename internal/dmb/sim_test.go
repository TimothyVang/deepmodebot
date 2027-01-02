package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
)

func Test_Sim_SIMStoreSerializationSortsNestedKeysWithoutReorderingAttempts(t *testing.T) {
	data, err := jsonx.Parse(`{"z":[{"c":3,"a":1},false],"b":null}`)
	if err != nil {
		t.Fatal(err)
	}
	if simJSON(data) != `{"b":null,"z":[{"a":1,"c":3},false]}` {
		t.Fatal("assert failed: simJSON(data) != `{\"b\":null,\"z\":[{\"a\":1,\"c\":3},false]}`")
	}
}
