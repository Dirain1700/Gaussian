# 計算ランナー（v1・v2）

ジョブ受付・エンジン選択は呼出側が担当する。登録時に選んだエンジン、版、数値条件の組を calculation.json に固定し、その**保存バイト列**の SHA256 を段階要求に入れる。プロファイル名はエンジン・版との組で解釈する。実装するエンジンはPsi4 1.11のみ。エンジンの推定・自動置換はしない。

プロジェクトルートで専用環境のPythonから、次のように1段階を起動する（親ディレクトリは既存、出力先は未作成）。

```sh
.runtime/psi4/bin/python -m runner.psi4_runner request.json calculation.json stage-output
```

v1の calculation.json の書式例（座標はÅ）。v1は従来の中性閉殻・C/H・Cartesian 6D・固定RKSプロファイル。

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

v1の `stage` は `opt` または `single_point`。v2の `closed-shell-cartesian-direct-v2` は
calculation.json に `task`（`freq`・`opt_freq`・`scan`）と、以下を追加する。

- Freq系：`frequency_derivative`（HFは `analytic_hessian`、B3LYPは `gradient_finite_difference`）。Psi4の微分次数を固定し、実行時に変更しない。
- Scan：`scan`（`kind`、1始まりの `atoms`、初期値 `start`、増分数 `steps`、刻み `step`）。

v2段階要求は `schema_version: 2`、段階 `opt`・`freq`・`scan_point`、
`geometry`（Opt後のFreqとScan第2点以降に直前の収束構造、それ以外はnull）、
`point_index`（0始まり、Scan以外はnull）、`export`（Opt後のFreqだけfalse）を使う。
結果には点番号・目標値、Freqには波数・取得可能なIR強度と熱化学情報を含める。
1段階1プロセスで、単体起動時の既定は1スレッド・内部512MiB。
ワーカーはエンジン資源を `--threads`／`--memory-mib`、ジョブ全体の上限を `--check-cgroup-cores`／`--check-cgroup-mib` で渡す。
Psi4起動前にcgroupのCPU・メモリ・スワップ制限を検査する。旧ワーカーのように `--check-cgroup-cores` がない場合は、CPU上限の検査に `--threads` を使う。
ジョブ全体の制限・停止・段階順序はGoの責務。任意のPsi4オプションやPythonコードは受け取らない。

- 入力・条件不一致、または既存出力先は終了コード2。既存結果を上書きしない。
- 計算失敗は終了コード1。書込可能なら result.json に理由を残す。
- 正常に計算した場合は manifest.json の後に result.json を公開する。版、ID、段階、エンジン、条件ハッシュを照合して読む。構造は原子順のÅ、電子エネルギーはHartree。Psi4ネイティブログは psi4.out。
- FCHKとNPYはその計算の波動関数から生成する。個別の出力失敗はmanifestに残し、計算の収束とは区別する。終了コード0だけで出力が揃ったとは判断しない。途中終了・書込不能で終端結果がなければ未確認と扱い、自動再投入しない。
