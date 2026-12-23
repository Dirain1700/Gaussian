# 計算ランナー（v1・v2）

ジョブ受付・エンジン選択は呼出側が担当する。登録時に選んだエンジン、版、数値条件の組を calculation.json に固定し、その**保存バイト列**の SHA256 を段階要求に入れる。プロファイル名はエンジン・版との組で解釈する。実装するエンジンはPsi4 1.11のみ。エンジンの推定・自動置換はしない。

## 専用Python環境のセットアップ

Linux x86_64（Ubuntu 24.04のWSL2で検証）で、リポジトリールートから実行する。
[ロックファイル](psi4-linux-64.lock) は検証したconda-forgeのパッケージとSHA-256を固定している。
Psi4 1.11・Python 3.12に加え、OptKingとQCEngineも同じ組み合わせで入る。
環境とパッケージキャッシュ用に数GiBのディスク空き容量が必要。既存のPython環境やシェル初期化ファイルは変更しない。

Micromambaがない場合は、[公式の2.10.0リリース](https://github.com/mamba-org/micromamba-releases/releases/expanded_assets/2.10.0-0)から配置する。すでにインストール済みならこの手順は不要。

```sh
(
    set -eu
    mkdir -p .runtime/micromamba/bin
    download=$(mktemp -d .runtime/micromamba/.download.XXXXXX)
    trap 'rm -rf -- "$download"' EXIT
    curl --fail --location --retry 3 \
        https://github.com/mamba-org/micromamba-releases/releases/download/2.10.0-0/micromamba-linux-64 \
        --output "$download/micromamba"
    printf '%s  %s\n' '701f39c06f8e6a670a0e186c8479b9e5c0502a2f0cda6cef65d83bdd2875e8bd' \
        "$download/micromamba" | sha256sum --check -
    install -m 755 "$download/micromamba" .runtime/micromamba/bin/micromamba
)
```

次に専用環境を作る。

```sh
bash runner/setup-psi4.sh
```

スクリプトは `.runtime/micromamba/bin/micromamba`、次にPATH上のMicromambaを探す。
別の場所にある場合は `MICROMAMBA=/path/to/micromamba` を指定できる。
成功するとPsi4 1.11の読込とランナーの単体テストを確認し、`.runtime/psi4/bin/python` を表示する。
すでに環境がある場合は上書きしない。別環境を作るなら `bash runner/setup-psi4.sh .runtime/psi4-next` のように未作成のディレクトリーを渡す。
失敗して環境が一部だけ作られた場合は、別の新しいディレクトリーを指定してやり直す。
Conda環境は作成先に依存するため、作成後にディレクトリーを移動しない。

### 実際に1回計算して確認する

同じくリポジトリールートから実行する。別の場所にインストールした場合は最初の `runner_python` を置き換える。
原本・DB・既存ジョブに触れず、H₂の単一点計算とFCHK・NPYの出力を確認する。

```sh
runner_python="$PWD/.runtime/psi4/bin/python"
check=$(mktemp -d "$PWD/.runtime/psi4-check.XXXXXX")
"$runner_python" -E -s - "$check" <<'PY'
import hashlib
import json
from pathlib import Path
import subprocess
import sys

work = Path(sys.argv[1])
calculation = work / "calculation.json"
raw = json.dumps({
    "engine": "psi4", "engine_version": "1.11", "profile": "rks-b3lyp-6d-direct-v1",
    "method": "B3LYP", "basis": "6-31G(d)", "angular": "6D",
    "charge": 0, "multiplicity": 1, "units": "angstrom",
    "atoms": [{"element": "H", "xyz": [0, 0, z]} for z in (0, 0.74)],
}).encode()
calculation.write_bytes(raw)
request = work / "request.json"
request.write_text(json.dumps({
    "schema_version": 1, "job_id": "setup-check", "run_id": "setup-check",
    "stage": "single_point", "calculation_sha256": hashlib.sha256(raw).hexdigest(),
}), encoding="utf-8")
output = work / "stage"
subprocess.run([sys.executable, "-E", "-s", "-m", "runner.psi4_runner",
                str(request), str(calculation), str(output)], check=True)
result = json.loads((output / "result.json").read_text())
if result["compute_status"] != "converged" or result["export_status"] != "complete":
    raise SystemExit(f"計算またはFCHK・NPY出力を確認できません: {output}")
print(f"計算・FCHK・NPYを確認: {output}")
PY
```

この単体試験はGoワーカーやcgroup制限の検証ではない。
既定の場所に作成した環境は [worker.json](../worker.json) を変更せず使える。
別の場所に作成した場合は `python` にその環境の `bin/python` を指定する。
VPSへ事前ビルドしたバイナリを配置する場合も、`runner_root` には `runner/psi4_runner` を含むディレクトリーを指定する。
実際のワーカーにはLinuxのsystemdユーザーマネージャーとcgroup v2が必要。
起動とDB設定は [アプリの手順](../README.md#登録した計算を実行する) を参照。

## ランナーの直接起動とJSON契約

プロジェクトルートで専用環境のPythonから、次のように1段階を起動する（親ディレクトリは既存、出力先は未作成）。

```sh
.runtime/psi4/bin/python -m runner.psi4_runner request.json calculation.json stage-output
```

v1の calculation.json の書式例（座標はÅ）。v1は中性閉殻・Cartesian 6D・固定RKSプロファイル。
単一点はC/H、単独のOptはC/H/N/Sを受け付ける。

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
  FreqはC/H/N/O/Sと、B3LYPではClも受け付ける。B3LYPのOpt+Freqは両段階でC/H/N/O/S/Clを受け付ける。
- Scan：`scan`（`kind`、1始まりの `atoms`、初期値 `start`、増分数 `steps`、刻み `step`）。
  B3LYPの6-31Gと6-31G(d)でC/H/N/O/S/Clを受け付ける。
  任意の `scan_hessian_update` は `bfgs`（標準、または省略）か `none`（更新なし）。
  この値は条件ハッシュに含まれ、段階要求で上書きできない。省略時は登録済みのv2 Scanと同じ挙動。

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
  Psi4 1.11の有限差分Freqが返す波動関数には収束軌道がないため、その段階では書き出さない。Freq単独では両形式の未出力理由をmanifestに記録し、Opt+Freqの出力にはOptの波動関数を使用する。
