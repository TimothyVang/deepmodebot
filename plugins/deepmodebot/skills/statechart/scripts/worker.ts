import path from "node:path";
import { pathToFileURL } from "node:url";
import { inspect } from "node:util";
import { checkView } from "./frontends/view.ts";
import { checkModel, messageOf, nativeReport, publish, type WireResult } from "./native.ts";

const [stage, specFile, configFile, viewFile] = process.argv.slice(2);

try {
  const done = path.join(stage, "done");
  if (!viewFile || viewFile.endsWith(".json")) {
    process.exit(await nativeReport(specFile, configFile, done, viewFile));
  }
  const view = checkView(await import(pathToFileURL(path.resolve(viewFile)).href), inspect);
  const result = await checkModel<WireResult>(specFile, configFile);
  process.exit(publish(result, done, view));
} catch (error) {
  console.error(messageOf(error));
  process.exit(2);
}
