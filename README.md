# Gaussian計算アプリ

Goサーバーとstrict TypeScript／Webpackのブラウザー画面を予定している。
現在は[Psi4計算ランナー](runner/README.md)と実験用プログラムを実装済み。
アプリ本体のサーバーやDBスキーマはまだ実装していない。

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
`.env`はGit管理対象外。

```sh
docker compose config --quiet
docker compose up -d --wait
docker compose ps
```

- ホストからの接続先：`127.0.0.1:5432`（ポート変更時はその値）
- DB名／初期管理ユーザー：`gaussian`／`gaussian`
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
コンテナー再作成後のデータ保持を確認済み。アプリ本体との接続・スキーマは未検証。

イメージ取得時に`docker-credential-desktop.exe`が見つからない場合は、
Docker CLIが参照する認証ヘルパー設定と実行環境が一致していない。
今回の検証では空の一時`DOCKER_CONFIG`で公開イメージを取得し、既存の認証設定は変更していない。

参考：[PostgreSQLのバージョン方針](https://www.postgresql.org/support/versioning/)、[公式Dockerイメージ](https://hub.docker.com/_/postgres)。
