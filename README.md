# Gaussian計算アプリ

Goサーバーとstrict TypeScript／Webpackのブラウザー画面を予定している。
現在はGoのGJF入力検査・ブラウザー受付、[Psi4計算ランナー](runner/README.md)、実験用プログラムを実装済み。
登録したジョブは、Webとは別のGoワーカーが受付順に1件ずつ実行する。

## ブラウザーからGJFを登録する

専用のPostgreSQLを用意する（新規のローカル環境は下のPostgreSQL節を参照）。
リポジトリールートの`.env.example`を`.env`へコピーしてパスワードを設定する。
Goの`serve`・`worker`・`migrate`はカレントディレクトリーの`.env`を自動で読み込む。
ComposeとGoで`POSTGRES_DB`・`POSTGRES_USER`・`POSTGRES_PASSWORD`・`POSTGRES_PORT`を共有する。
Goは`POSTGRES_HOST`（既定127.0.0.1）の公開ポートへ接続し、コンテナー内部は5432のままとする。
パスワード中の`@`・`:`・`/`などはGo側で接続URLへエンコードするため、手動でのURL作成は不要。

```sh
go run ./cmd/gaussianweb migrate
go run ./cmd/gaussianweb serve
```

シェル等に設定済みの環境変数は`.env`より優先し、環境変数へ読み込んだ値を書き戻さない。
非空の`DATABASE_URL`を指定した場合はそちらを優先する（従来のサービス設定も継続利用可能）。
`-env-file /path/to/settings.env`で別ファイル、`-env-file=`でファイル読込なしにできる。
既定の`.env`がない場合も環境変数だけで動くが、明示した別ファイルの読込失敗はエラーにする。
`POSTGRES_SSLMODE`の既定はローカル用の`disable`。接続先に合わせて変更する。

[ローカル受付画面](http://127.0.0.1:8080/)でGJFを選び、「入力を検証」で下書きを作る。
検証エラーの場合は表示された行を手元で直して再選択する。成功したら要求値と実効条件を確認し、
実行時間上限を指定して「この条件で登録」を押す。ジョブIDの表示で受付完了。JavaScriptは不要。

`serve`は既定でループバックのみ。下書きのURLは再読込・サーバー再起動後も有効。
`-listen`、`-draft-ttl`（既定24h）、`-max-upload-bytes`（既定1MiB）で変更できる。
未登録の期限切れ原本は定期回収する（期限切れは410、回収後は404）。登録した原本は回収しない。
認証・TLSは内蔵しないので、リモートから使う場合は設計どおりアクセスを限定する。
DDLは`migrate`だけが実行する。権限を分ける環境では、専用DBのDDLロールでマイグレーション後、
実行ロールに接続・スキーマUSAGE、`gaussian_drafts`のSELECT/INSERT/UPDATE/DELETE、
`gaussian_jobs`・`gaussian_submissions`のSELECT/INSERTを許可する。

JSON APIで検証する例：

```sh
curl -F engine=psi4 -F file=@input.gjf http://127.0.0.1:8080/api/v1/drafts
```

成功時は201と下書きURL（Location）。登録は別の `POST /api/v1/jobs` にJSONで
`draft_id`、`revision`、`conditions_version`、`effective_resources`、`time_limit_hours`、
UUIDの`idempotency_key`を送る。再送時は同じ内容・キーを使う。
登録後は `GET /api/v1/jobs/{id}` で照会できる。

## 登録した計算を実行する

Linuxのsystemdユーザーマネージャーとcgroup v2（CPU・memoryコントローラー）、Psi4 1.11の専用Python環境が必要。
DBだけがCompose内で動き、Webとワーカーはホストで動く。既存DBも最初に上記の `migrate` を再実行する。
ワーカー用DBロールには `gaussian_jobs` のSELECT・UPDATEと `gaussian_drafts` のSELECTを付与する。

```sh
# serve と同じリポジトリールート、別のターミナルで実行
go run ./cmd/gaussianweb worker
```

`worker -once` は1件だけ処理する（空なら終了）。常駐モードは次の登録を待つ。
ジョブ詳細で「状態を更新」を押すと、待機中・計算中・完了・失敗、完了時の電子エネルギー（Hartree）と波動関数出力状態を確認できる。

設定は [worker.json](worker.json) にまとめている。別ファイルを使う場合は `serve -config PATH` と `worker -config PATH` で同じものを指定する。
編集後は両プロセスを再起動する。資源・時間の設定を変えると、変更前の未登録下書きは再アップロードが必要。
**登録済みジョブには、登録時に確認した資源値と時間を適用する。** 動作中のunitの上限は変更しない。先頭の待機ジョブが現在のワーカーのCPU・メモリ予算を超える場合、値を縮小せず待機を続け、理由をワーカーログへ出す。

| キー                      | 用途                                                                                |
| ------------------------- | ----------------------------------------------------------------------------------- |
| cores                     | Psi4・数値ライブラリのスレッド数とCPU時間枠。1ならCPUQuota=100%（コア固定ではない） |
| job_memory_mib            | 計算プロセス群全体のMemoryMax。スワップは0に制限                                    |
| engine_memory_mib         | Psi4内部メモリ。ジョブ全体の枠より小さくする                                        |
| default_hours / max_hours | 登録画面で選ぶ実行時間の既定・上限（1～168時間）。実行時はRuntimeMaxSecで停止       |
| python / runner_root      | 専用Pythonのパスと、固定ランナーパッケージを含むディレクトリー                      |
| work_dir                  | 実行ID別に入力・ログ・結果・波動関数を保存する非公開ディレクトリー                  |

相対パスの基準は設定ファイルのディレクトリー。初期値は1コア、ジョブ1024 MiB、内部512 MiB、同時1件。大きな値に変えても同時件数は増えない。
systemdまたは必要な制限が利用できない場合、無制限実行へ切り替えない。

ワーカー停止やDB一時不通で計算を再投入しない。同じホスト・ユーザー・作業ディレクトリーで再起動すると既存unitの終了を待ち、
保存結果を照合してDBへ反映する。実行中はホストや作業ディレクトリーを変えない。
実行IDと同名のディレクトリーの `unit.log` はsystemdの終了理由、`runner.log` はランナー診断、
`stage/` は計算結果・Psi4ログ・FCHK・NPY。終端結果が欠けている場合は完了扱いせず、出力だけが失敗した場合は収束済みエネルギーを保持する。
ワーカーはDBの待機ジョブ（導入前の登録も含む）を処理するので、試験は別の専用DBで行う。

## GJF入力の検査（Go）

`go run ./cmd/gaussianweb inspect-gjf input.gjf` で入力を検査する。標準入力から読む場合は次のとおり。

```sh
go run ./cmd/gaussianweb inspect-gjf - <<'GJF'
# Opt B3LYP/6-31G(d)

Hydrogen

0 1
H 0 0 0
H 0 0 0.74
GJF
```

成功時は標準出力に確認用JSONを返す。ジョブ登録や計算は行わない。対応範囲は中性一重項のC/H、
Cartesian座標（Å）、B3LYP/6-31G(d)の6D、Optまたは単一点。手法・基底は明示が必要。
`Geom=Connectivity`の接続表は1始まりの原子番号で保存するが、最適化の拘束には変換しない。
`%chk`はラベル、`%mem`・`%nprocshared`は要求値として表示するだけで、ファイルや資源を割り当てない。
Freq・Scan・5D・外部ファイル参照などの未対応指定は非ゼロ終了とし、別条件に置換しない。

## 開発チェック

Node.js 24以降、pnpm 11.24.0、Go 1.27.2、golangci-lint 2.15.0で動作確認。
ルートの[package.json](package.json)で開発ツールをまとめて管理する。

```sh
pnpm install --frozen-lockfile
pnpm check
```

| コマンド                                  | 対象                                           |
| ----------------------------------------- | ---------------------------------------------- |
| `pnpm lint` / `pnpm lint:fix`             | JS設定・ツール、ブラウザーTSのESLint／自動修正 |
| `pnpm tsc`                                | `web/src`のstrict型チェック。出力は生成しない  |
| `pnpm format` / `pnpm format:check`       | Prettierの整形／差分チェック                   |
| `pnpm lint:go`                            | golangci-lintによるGoの検査                    |
| `pnpm format:go` / `pnpm format:go:check` | gofmtの整形／差分チェック                      |
| `pnpm test:go`                            | 各Goモジュールの`go test`                      |

[Makefile](Makefile)からも`make check`、`make golint`、`make gofmt`などで実行できる。
TypeScriptは型付きESLintと互換性のある6.0.3に固定し、[web/tsconfig.json](web/tsconfig.json)で
ブラウザー用の型・Bundler解決を指定する。Webpack導入時も型チェックは別コマンドとして残す。
TSソースがまだ存在しない場合は、設定だけを検証して`SKIP`を表示する。
最初のTS実装から型検査が有効になる。チェックを通すための空ソースは作らない。

### Goの整形とlintを競合させない

Goの整形は**gofmtだけ**に統一する。[VS Code設定](.vscode/settings.json)と
[golangci-lint設定](.golangci.yaml)も同じ方針とし、gofumptや暗黙の`gofmt -s`は使用しない。
`linters.default: all`は使わず、`errcheck`・`govet`・`ineffassign`・`staticcheck`・`unused`を有効にした。
空行・行長・importグループを独自に強制する`wsl`・`nlreturn`・`lll`・`gci`などは有効にしない。
保存後に整形を戻すための`lint --fix`は不要。整形変更は`pnpm format:go`へ集約する。
参考：[golangci-lintのgofmt設定](https://golangci-lint.run/docs/formatters/configuration/#gofmt)。

Goのチェックは、Git管理対象と未追跡・非ignoreのGoソースから所属モジュールを探して実行する。
[本体](go.mod)と[実験比較プログラム](experiments/orca-smoke/compare/go.mod)は別モジュールとして検査する。

Prettierは4スペース・ダブルクォート・120桁を基本とし、YAMLだけ2スペースにする。
[除外設定](.prettierignore)で実験・ランナー・実行データ・元入力や参照結果を一括整形から保護する。
GoはPrettierの対象外。VS Codeの推奨拡張は[extensions.json](.vscode/extensions.json)に記載。

## PostgreSQL

[docker-compose.yaml](docker-compose.yaml)はPostgreSQL 18.7の**新しい専用インスタンス**を起動する。
既存コンテナーの更新や既存DBからのデータ移行は行わない。
既存Docker版PostgreSQLを使う場合は、このインスタンスを追加起動する必要はない。

### 初回起動

Docker EngineとDocker Compose v2を使用し、リポジトリールートで実行する。

```sh
cp -n .env.example .env
chmod 600 .env
```

作成した`.env`の`POSTGRES_PASSWORD`に空でないパスワードを設定する。
`$`を含む値は、[設定例](.env.example)と同様にシングルクォートで囲む。
既存サービスが5432ポートを使用する場合は`POSTGRES_PORT`を変更する。
DB名・初期ユーザーも`POSTGRES_DB`・`POSTGRES_USER`で変更できる。
GoとComposeで同じ値を使うため、パスワードは設定例どおりシングルクォートで囲む。
`.env`はGit管理対象外。

```sh
docker compose config --quiet
docker compose up -d --wait
docker compose ps
```

- ホストからの接続先：`127.0.0.1:5432`（ポート変更時はその値）
- DB名／初期管理ユーザー：`POSTGRES_DB`／`POSTGRES_USER`（どちらも既定`gaussian`）
- データ：名前付きボリュームの`/var/lib/postgresql`以下に永続化
- 外部公開：ループバックアドレスのみ

`POSTGRES_*`の初期化設定は、空のデータ領域を初めて起動するときに適用される。
初期化済みDBのパスワードは`.env`を書き換えるだけでは変わらない。
初期ユーザーは管理用なので、アプリ接続用の権限はDBスキーマ実装時に分離する。

### 接続・停止

```sh
docker compose exec postgres psql -U gaussian -d gaussian
docker compose stop
docker compose start --wait
```

`docker compose down`でもデータボリュームは残る。
**`docker compose down --volumes`はDBデータを削除するため、通常の停止には使わない。**

### バックアップ・更新

バックアップはリポジトリー外の、アクセスを制限したディレクトリーへ保存する。
次の例では、その保存先で絶対パスの`-f`を指定して実行する。

```sh
umask 077
docker compose -f /absolute/path/to/gaussian/docker-compose.yaml exec -T postgres pg_dump -U gaussian -d gaussian -Fc > gaussian.dump
```

アプリを停止し、バックアップを取得してから18.x内のマイナー更新を行う。

```sh
docker compose pull postgres
docker compose up -d --wait postgres
docker compose exec -T postgres psql -U gaussian -d gaussian -c 'SELECT version();'
```

18.x内の更新と、17以前から18へのメジャー更新は別手順。
メジャー更新は`pg_dump`／`pg_restore`または`pg_upgrade`で移行する。
旧版のデータボリュームをそのまま付け替えない。

### 確認状況

分離した一時Composeプロジェクトで、18.7の起動、TCPパスワード接続、
ヘルスチェック、ループバックへのポート割当、18用データディレクトリー、
コンテナー再作成後のデータ保持を確認済み。ブラウザー受付も分離した18.7で、原本保存・再起動後の下書き取得・並行登録を確認済み。

イメージ取得時に`docker-credential-desktop.exe`が見つからない場合は、
Docker CLIが参照する認証ヘルパー設定と実行環境が一致していない。
今回の検証では空の一時`DOCKER_CONFIG`で公開イメージを取得し、既存の認証設定は変更していない。

参考：[PostgreSQLのバージョン方針](https://www.postgresql.org/support/versioning/)、[公式Dockerイメージ](https://hub.docker.com/_/postgres)。
