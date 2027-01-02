package dmb

import (
	"testing"
)

func Test_Perf_PerfDistinguishesPythonAsyncFunctionsAndLoopBodies(t *testing.T) {
	rows := perfScan("x.py", `async def run():
    requests.get(url)
    for x in xs:
        await db.execute(x)
        await render(x)
    await render(y)
def sync():
    requests.get(url)`, "py")
	if len(rows) != 3 {
		t.Fatal("assert failed: len(rows) != 3")
	}
	if !(rows[0].Line == 2 && rows[1].Line == 4 && rows[2].Line == 5) {
		t.Fatal("assert failed: !(rows[0].Line == 2 && rows[1].Line == 4 && rows[2].Line == 5)")
	}
}
