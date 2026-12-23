# Gaussian計算アプリ

Goサーバーとstrict TypeScript／Webpackのブラウザー画面で、Gaussian入力を受け付けてPsi4 1.11で計算する。
対応する計算は、単一点・Opt・Freq・Opt+Freq・1次元の緩和Scan。
対応条件と制限は下記、および [Psi4計算ランナー](runner/README.md) を参照。
登録したジョブは、Webとは別のGoワーカーが受付順に1件ずつ実行する。

## 事前ビルド

初回とコードを更新したときに、リポジトリールートでビルドする。

```sh
pnpm install --frozen-lockfile
make build
```

`make build` はブラウザー画面を先にビルドし、そのアセットを埋め込んだ実行ファイルを
`dist/gaussianweb` に生成する。起動のたびのコンパイルは不要。
ビルドに失敗した場合は直前の実行ファイルを残す。ビルドだけでは稼働中のプロセスは切り替わらないので、
新版を使うときはWebとワーカーを新しい実行ファイルで起動し直す。
実行先にはGo・Node.jsは不要だが、対象OS・アーキテクチャ用の実行ファイルと設定を用意する。
ワーカーには別途Psi4環境と固定Pythonランナーが必要。[セットアップ手順](runner/README.md#専用python環境のセットアップ)を参照。

## ブラウザーからGJFを登録する

専用のPostgreSQLを用意する（新規のローカル環境は下のPostgreSQL節を参照）。
リポジトリールートの`.env.example`を`.env`へコピーしてパスワードを設定する。
`serve`・`worker`・`migrate`はカレントディレクトリーの`.env`を自動で読み込む。
ComposeとGoで`POSTGRES_DB`・`POSTGRES_USER`・`POSTGRES_PASSWORD`・`POSTGRES_PORT`を共有する。
Goは`POSTGRES_HOST`（既定127.0.0.1）の公開ポートへ接続し、コンテナー内部は5432のままとする。
パスワード中の`@`・`:`・`/`などはGo側で接続URLへエンコードするため、手動でのURL作成は不要。

```sh
./dist/gaussianweb migrate
./dist/gaussianweb serve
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
`gaussian_jobs`のSELECT/INSERTと中止用のUPDATE（`state`、`finished_at`）、
`gaussian_submissions`のSELECT/INSERT、`gaussian_scan_points`のSELECTを許可する。

JSON APIで検証する例：

```sh
curl -F engine=psi4 -F file=@input.gjf http://127.0.0.1:8080/api/v1/drafts
```

成功時は201と下書きURL（Location）。登録は別の `POST /api/v1/jobs` にJSONで
`draft_id`、`revision`、`conditions_version`、`effective_resources`、`time_limit_hours`、
UUIDの`idempotency_key`を送る。再送時は同じ内容・キーを使う。
`effective_resources` は下書きからコピーする。`engine_threads` を省略した旧形式は、`cores` と同じスレッド数を指定したものとして扱う。
Scanの登録では `scan_hessian_update` に `bfgs`（標準、または省略）か `none`（更新なし）を指定できる。
登録後は `GET /api/v1/jobs/{id}` で照会できる。

[ジョブ一覧](http://127.0.0.1:8080/jobs) では、登録済みの計算を新しい順に確認できる。
状態で絞り込み、入力ファイル名を選ぶと詳細を開ける。Scanには収束済み点数と全点数を表示する。
JSONでは `GET /api/v1/jobs` を使い、必要に応じて `state=running` などで絞り込む。
`next_before` が返された場合は、同じ絞り込み条件のまま `before` にその値を渡すと次のページを取得できる。

## 登録した計算を実行する

Linuxのsystemdユーザーマネージャーとcgroup v2（CPU・memoryコントローラー）、Psi4 1.11の専用Python環境が必要。
DBだけがCompose内で動き、Webとワーカーはホストで動く。既存DBも最初に上記の `migrate` を再実行する。
ワーカー用DBロールには `gaussian_jobs` のSELECT・UPDATE、`gaussian_drafts` のSELECT、
`gaussian_scan_points` のSELECT・INSERTを付与する。

```sh
# serve と同じリポジトリールート、別のターミナルで実行
./dist/gaussianweb worker
```

`worker -once` は1件だけ処理する（空なら終了）。常駐モードは次の登録を待つ。
ジョブ詳細で「状態を更新」を押すと、状態、電子エネルギー（Hartree）、波動関数出力状態を確認できる。
「ジョブを中止」は待機中または計算中のジョブに表示される。待機中ならその場で取り消し、計算中なら
ワーカーが停止を確認するまで「中止処理中」と表示する。保存済みの結果（Scanの収束点など）は残る。
APIで中止するには `POST /api/v1/jobs/{id}/cancel` を使う（本文不要）。停止待ちは202、それ以外は200で
現在の状態を返す。完了済みのジョブは変更しない。
Freqでは波数・取得可能なIR強度・熱化学値を表示し、虚振動を負の波数で区別する。
Opt後にFreqが失敗しても、Optの収束構造と出力は保持する。
Scanは計算中から収束済み点を順に表示し、グラフ・スライダーから選択した点を3Dで確認できる。
相対電子エネルギーのゼロ基準と単位を切り替えられ、設定を反映したCSVとPNG、選択した点のXYZを取得できる。
Scanが途中で終了した場合は、完成した点を残し、未完了点をゼロとして扱わない。

設定は [worker.json](worker.json) にまとめている。別ファイルを使う場合は `serve -config PATH` と `worker -config PATH` で同じものを指定する。
設定を変更したらWeb・ワーカーを再起動する。CPU枠とスレッド数を分ける場合は、両方を新しい版に入れ替えてから新規登録する。
資源・時間の設定を変えると、変更前の未登録下書きは再アップロードが必要。
**登録済みジョブには、登録時に確認した資源値と時間を適用する。** 動作中のunitの上限は変更しない。先頭の待機ジョブが現在のワーカーのCPU・メモリ予算を超える場合、値を縮小せず待機を続け、理由をワーカーログへ出す。

| キー                      | 用途                                                                             |
| ------------------------- | -------------------------------------------------------------------------------- |
| cores                     | ジョブ全体のCPU時間上限。2ならCPUQuota=200%（2 vCPU分、コア固定ではない）        |
| engine_threads            | 1段階・Scan 1点のPsi4／数値ライブラリのスレッド数。省略時はcoresと同じ           |
| cpu_weight                | 計算unitの相対CPU優先度（systemd CPUWeight、1～10000）。0・省略ならsystemdの既定 |
| job_memory_mib            | 計算プロセス群全体のMemoryMax。スワップは0に制限                                 |
| engine_memory_mib         | Psi4内部メモリ。ジョブ全体の枠より小さくする                                     |
| default_hours / max_hours | 登録画面で選ぶ実行時間の既定・上限（1～168時間）。実行時はRuntimeMaxSecで停止    |
| python / runner_root      | 専用Pythonのパスと、固定ランナーパッケージを含むディレクトリー                   |
| work_dir                  | 実行ID別に入力・ログ・結果・波動関数を保存する非公開ディレクトリー               |

相対パスの基準は設定ファイルのディレクトリー。付属設定は2 vCPU分の上限・4スレッド、優先度20、ジョブ1024 MiB、内部512 MiB、同時1件。
4スレッドは2 vCPU分の上限を共有するため、4コア分は使わない。Scanの点は直前の収束構造を使い、順番に処理する。
CPU優先度は競合時の比率であり、20%の固定制限ではない。Web・Docker上のDBとの優先関係はVPSのcgroup階層で確認する。
1 vCPU分・1スレッドで運用する場合は両方を1にする。大きな値に変えても同時件数は増えない。
systemdまたは必要な制限が利用できない場合、無制限実行へ切り替えない。

ワーカー停止やDB一時不通で計算を再投入しない。同じホスト・ユーザー・作業ディレクトリーで再起動すると既存unitの終了を待ち、
保存結果を照合してDBへ反映する。実行中はホストや作業ディレクトリーを変えない。
実行IDと同名のディレクトリーの `unit.log` はsystemdの終了理由、`runner.log` はランナー診断、
`stage/` は単一点・Opt・単独Freq、`freq/` はOpt後のFreq、`points/` はScanの点別計算結果・Psi4ログ。
波動関数（FCHK・NPY）はOpt+FreqならOpt段階、Scanなら最後の収束点に残す。
終端結果が欠けている場合は完了扱いせず、出力だけが失敗した場合は収束済みエネルギーを保持する。
ワーカーはDBの待機ジョブ（導入前の登録も含む）を処理するので、試験は別の専用DBで行う。

## GJF入力の検査（Go）

`./dist/gaussianweb inspect-gjf input.gjf` で入力を検査する。標準入力から読む場合は次のとおり。

```sh
./dist/gaussianweb inspect-gjf - <<'GJF'
# Opt B3LYP/6-31G(d)

Hydrogen

0 1
H 0 0 0
H 0 0 0.74
GJF
```

成功時は標準出力に確認用JSONを返す。ジョブ登録や計算は行わない。対応範囲は中性閉殻一重項、
Cartesian座標（Å）、気相で、手法・基底は明示が必要。

| 計算     | 対応する手法・基底                                                    | 元素                       |
| -------- | --------------------------------------------------------------------- | -------------------------- |
| 単一点   | B3LYP/6-31G(d)、Cartesian 6D                                          | C/H                        |
| Opt単独  | B3LYP/6-31G(d)、Cartesian 6D                                          | C/H/N/S                    |
| Freq     | HF/6-31G(d)（解析Hessian）、B3LYP/6-31G(d)（解析勾配の有限差分）      | C/H/N/O/S、B3LYPではClも可 |
| Opt+Freq | B3LYP/6-31G(d)、Cartesian 6D。Opt収束後に解析勾配の有限差分によるFreq | C/H/N/O/S/Cl               |
| 緩和Scan | B3LYP/6-31G または B3LYP/6-31G(d)、Cartesian                          | C/H/N/O/S/Cl               |

B3LYPの数値Hessianは登録前に方式を明示する。Gaussian側の解析Hessianと同じ計算方式ではない。
B3LYPのFreq単独は振動解析結果を保存するが、収束軌道を取得できないためFCHK・NPYは出力しない。
Opt+Freqでは収束したOptの波動関数から出力する。
Scanは `Opt=ModRedundant` と単一の `B i j S n Δ`・`A i j k S n Δ`・`D i j k l S n Δ`、
または種別文字を省いた同等形式を受け付ける。距離はÅ、角度は度、初期点を含め `n+1` 点（最大10000点）。
共有するジョブの時間・CPU・メモリ枠の中で、指定座標を固定し、直前の収束構造から残りの自由度を最適化する。
登録画面で選んだヘッセ行列の更新方式は、ジョブの全点に適用され、ジョブ詳細で確認できる。
「更新しない（NONE）」は最適化の進み方だけを変え、計算手法・基底・拘束座標・収束基準は変更しない。
未収束点の自動再試行は行わず、登録済みジョブの条件も変更しない。
`Geom=Connectivity`の接続表は1始まりの原子番号で保存するが、最適化の拘束には変換しない。
`%chk`はラベル、`%mem`・`%nprocshared`は要求値として表示するだけで、ファイルや資源を割り当てない。
5D、ScanとFreqの組み合わせ、追加拘束、外部ファイル参照などは受け付けず、別条件に置換しない。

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
ブラウザー用の型・Bundler解決を指定する。`pnpm build` はブラウザー用のビルドだけを行う。
型チェックのあとにWebpackでChart.js・3Dmol.jsを含むScan画面を生成する。
Goを含めたアプリ全体のビルドは `make build` を使う。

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
