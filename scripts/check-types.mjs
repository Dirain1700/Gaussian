import { spawnSync } from "node:child_process";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

import ts from "typescript";

const root = fileURLToPath(new URL("../", import.meta.url));
const configPath = fileURLToPath(new URL("../web/tsconfig.json", import.meta.url));
const config = ts.readConfigFile(configPath, ts.sys.readFile);
const diagnostics = config.error ? [config.error] : [];
const parsed = config.error ? undefined : ts.parseJsonConfigFileContent(config.config, ts.sys, `${root}web`);
diagnostics.push(...(parsed?.errors ?? []).filter((error) => error.code !== 18003));

if (diagnostics.length > 0) {
    console.error(
        ts.formatDiagnosticsWithColorAndContext(diagnostics, {
            getCanonicalFileName: (file) => file,
            getCurrentDirectory: () => root,
            getNewLine: () => "\n",
        })
    );
    process.exit(1);
}

if (parsed.fileNames.length === 0) {
    console.log("SKIP tsc: web/src has no TypeScript sources yet (configuration validated).");
} else {
    const require = createRequire(import.meta.url);
    const result = spawnSync(process.execPath, [require.resolve("typescript/lib/tsc.js"), "-p", configPath], {
        cwd: root,
        stdio: "inherit",
    });
    if (result.error) throw result.error;
    process.exit(result.status ?? 1);
}
