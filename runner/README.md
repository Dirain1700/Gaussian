# 計算ランナー（v1）

ジョブ受付・エンジン選択は呼出側が担当する。登録時に選んだエンジン、版、数値条件の組を calculation.json に固定し、その**保存バイト列**の SHA256 を段階要求に入れる。別エンジンを実装する際も同じ外側の要求・結果・manifestを使い、該当ランナーへ明示的に振り分ける。プロファイル名はエンジン・版との組で解釈する。ORCA、Freq、Scanはまだ実装していない。エンジンの推定・自動置換はしない。

プロジェクトルートで専用環境のPythonから、次のように1段階を起動する（親ディレクトリは既存、出力先は未作成）。

```sh
.runtime/psi4/bin/python -m runner.psi4_runner request.json calculation.json stage-output
```

calculation.json の書式例（座標はÅ）。初期実装は気相・中性閉殻・C/H・Cartesian 6D・固定RKSプロファイルのみ。下記は書式例であり、Gaussian参照との検証に使った分子はエタン。

```json
{
  "engine": "psi4", "engine_version": "1.11", "profile": "rks-b3lyp-6d-direct-v1",
  "method": "B3LYP", "basis": "6-31G(d)", "angular": "6D",
  "charge": 0, "multiplicity": 1, "units": "angstrom",
  "atoms": [{"element":"H","xyz":[0,0,0]}, {"element":"H","xyz":[0,0,0.74]}]
}
```

request.json の例。ハッシュ欄は実ファイルの `sha256sum calculation.json` の値に置き換える。

```json
{"schema_version":1,"job_id":"job-1","run_id":"run-1","stage":"opt","calculation_sha256":"<SHA256>"}
```

`stage` は `opt`（最適化）または `single_point`（比較診断）。1段階1プロセスで、単体起動時の既定は1スレッド・内部512MiB。ワーカーは登録値を --threads／--memory-mib で渡し、--check-cgroup-mib 指定時はPsi4起動前にcgroup上限を検査する。ジョブ全体の使用量制限・停止・スケジュールは呼出側の責務。任意のPsi4オプションやPythonコードは受け取らない。

- 入力・条件不一致、または既存出力先は終了コード2。既存結果を上書きしない。
- 計算失敗は終了コード1。書込可能なら result.json に理由を残す。
- 正常に計算した場合は manifest.json の後に result.json を公開する。版、ID、段階、エンジン、条件ハッシュを照合して読む。構造は原子順のÅ、電子エネルギーはHartree。Psi4ネイティブログは psi4.out。
- FCHKとNPYはその計算の波動関数から生成する。個別の出力失敗はmanifestに残し、計算の収束とは区別する。終了コード0だけで出力が揃ったとは判断しない。途中終了・書込不能で終端結果がなければ未確認と扱い、自動再投入しない。
