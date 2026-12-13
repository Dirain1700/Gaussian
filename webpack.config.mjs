import { fileURLToPath } from "node:url";

export default {
    mode: "production",
    entry: "./web/src/scan/page.ts",
    output: {
        path: fileURLToPath(new URL("./internal/httpui/assets", import.meta.url)),
        filename: "scan.js",
    },
    resolve: { extensions: [".ts", ".js"] },
    module: {
        rules: [
            {
                test: /\.ts$/,
                exclude: /node_modules/,
                loader: "ts-loader",
                options: {
                    configFile: fileURLToPath(new URL("./web/tsconfig.json", import.meta.url)),
                    compilerOptions: { noEmit: false },
                    transpileOnly: true,
                },
            },
        ],
    },
    performance: { hints: false },
};
