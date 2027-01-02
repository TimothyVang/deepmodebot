package dmb

import (
	"testing"
)

func Test_PerfJs_JSLoopChecksExcludeOneTimeOperandsTimersAndDeferredHandlers(t *testing.T) {
	source := `for (const item of await load()) {
  await new Promise(resolve => setTimeout(resolve, 50));
  button.addEventListener('click', () => db.query(item));
  await sleep(fetch(item));
  rows.forEach(row => db.query(row));
  await db.findOne(item);
}
while (await more()) {}`
	hits := perfJs("app.js", source, "js")
	if len(hits) != 4 {
		t.Fatal("assert failed: len(hits) != 4")
	}
	if !(hits[0].Line == 4 && hits[0].Rule == "PERF-ASYNC-002") {
		t.Fatal("assert failed: !(hits[0].Line == 4 && hits[0].Rule == \"PERF-ASYNC-002\")")
	}
	if !(hits[1].Line == 5 && hits[1].Rule == "PERF-DB-001") {
		t.Fatal("assert failed: !(hits[1].Line == 5 && hits[1].Rule == \"PERF-DB-001\")")
	}
	if !(hits[2].Line == 6 && hits[2].Rule == "PERF-DB-001") {
		t.Fatal("assert failed: !(hits[2].Line == 6 && hits[2].Rule == \"PERF-DB-001\")")
	}
	if hits[3].Line != 8 {
		t.Fatal("assert failed: hits[3].Line != 8")
	}
}

func Test_PerfJs_JSTimerExecutorsPreserveShadowingAndFrameTimestampChecks(t *testing.T) {
	source := `for (;;) {
  await new Promise(ok => requestAnimationFrame(ok));
  await new Promise(ok => requestAnimationFrame(() => ok()));
  await new Promise(ok => setTimeout(function (o\u006b) { return ok(); }, 5));
  await new Promise(ok => setTimeout(o\u{6b}, 5));
  await (sleep)(1).then(() => run());
}`
	hits := perfJs("app.ts", source, "ts")
	if !(len(hits) == 3 && hits[0].Line == 2 && hits[1].Line == 4 && hits[2].Line == 6) {
		t.Fatal("assert failed: !(len(hits) == 3 && hits[0].Line == 2 && hits[1].Line == 4 && hits[2].Line == 6)")
	}
}

func Test_PerfJs_TSXLoopCallbackChecksUnwrapGenericParametersAndImmediateInvocations(t *testing.T) {
	source := `for (const batch of batches) {
  batch.forEach(((<T,>(x: T) => db.query(x))<string>));
  (((async <T,>(x: T) => { await fetch(x); })<string>))(batch[0]);
  button.addEventListener('click', (((<T,>(x: T) => db.query(x))<Event>)));
}`
	hits := perfJs("app.tsx", source, "tsx")
	if !(len(hits) == 2 && hits[0].Line == 2 && hits[1].Line == 3) {
		t.Fatal("assert failed: !(len(hits) == 2 && hits[0].Line == 2 && hits[1].Line == 3)")
	}
}
