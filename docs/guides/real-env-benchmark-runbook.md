# 実環境ベンチマーク手順（1 回のセッションでまとめて測る）

[scalability-implementation-todo.md](../todo/scalability-implementation-todo.md) 5.1 の課題 1・2・3（書き込み側）を、本番相当のディスクで 1 回にまとめて測るための手順。測定項目の定義と判断の閾値は同 5.2、必要量 R の見積もりは 5.3 を正とし、本書は「何を・どの順で・何を記録するか」だけを置く。

## 0. なぜ実環境が要るか

dev（WSL2 上の kind）のディスクは fdatasync 8KiB が p50 約 3ms・p99 約 41ms、直列 commit が約 236 回/s（kind を全て止めても同じ、2026-11-08 計測）。ローカル NVMe（0.1〜0.5ms）や EBS gp3 クラス（1〜2ms 前後）より遅いため、commit に律速される Postgres ストアの数字（leveldb の 1/4〜1/7）は本番より悪く出ている可能性が高い。スループット（dd の 2〜6 GB/s）はホスト側のキャッシュが効いており使えない。

## 1. 環境

本番のディスク構成は未定のため、**本番で使う予定の種別に合わせる**。未定なら次の 2 つを両方測り、差を結論に書く。

| 候補 | 目的 |
|---|---|
| ローカル NVMe 相当（クラウドなら NVMe インスタンスストア） | 上限の見積もり |
| ネットワーク接続ディスク（EBS gp3 など。IOPS・スループットを明示してプロビジョニング） | 現実的な下限 |

最小構成: ノード 3 台以上（SeaweedFS の volume を別ノードに置くため）、各ノードに専用のデータディスク。Kubernetes は kind ではなく実クラスタ。測定用クライアントは別ノード（同じノードだと CPU を奪い合う）。測定後は環境を破棄できる前提で、費用は数時間分に収める。

## 2. 最初にやること（ゲート）

各ノードのデータディスクで、§7 の fsync テストを行い記録する。

- 8KiB `fdatasync` の p50 / p95 / p99 と直列 commit 回数/s
- `fio` が使えるなら 4KiB ランダム書き込み（`--fsync=1`）の IOPS

p50 が dev（約 3ms）と同程度なら、環境の選び直しを先に検討する（測る意味が薄い）。

## 3. 測定の順序

| 順 | 項目 | 5.2 の ID | 課題 | 主な出力 |
|---|---|---|---|---|
| 1 | filer の上限（leveldb と Postgres ストア、S3 同居と独立ゲートウェイ） | E1 | 1 | 構成別 req/s、p95/p99、律速箇所 |
| 2 | filer の複数台化（1・2・3 台、2 クラスタ以上から同時に書く） | E2 | 1 | 台数に対する伸び、整合性 |
| 3 | zot の push/pull（ローカルディスクと S3 バックエンド、Bearer 認証下） | E4 | 2 | 件/s と MiB/s、失敗数 |
| 4 | Postgres primary の書き込み TPS（iam / hydra / notification / metering） | — | 3 | DB 別 TPS、commit 遅延、DB 分離のトリガ値 |
| 5 | 長時間・混合負荷、bucket 数 100 / 1,000 / 10,000 | E3 | 1 | 時間経過での劣化、テーブル数の影響 |
| 6 | クラスタ内ローカル S3 の効果（条件付き） | E5 | 1・2 | 追加リソース、Platform 向け書き込みの減少 |
| 7 | 分散 KV（条件付き） | E6 | 1 | 閾値を満たさないときだけ |

1〜3 を先に済ませ、閾値の表（5.2）で 5〜7 の要否を決めてから進める。4 は 1〜3 と独立なので並行できる。

## 4. 各項目の条件

**共通**: 1 条件あたり 10 分（E3 は 2 時間）。結果はエラー率 0 を確認してから採用する。条件ごとに filer・Postgres・volume・クライアントの CPU とディスク使用率を記録する。ノード単位の CPU は metrics-server が無い環境では cgroup の `cpu.stat` の差分で取る。

**E1**
- オブジェクトサイズ 4KiB / 64KiB / 1MiB、同時 8 / 32 / 64、PUT と GET。ツールは `scripts/loadtest-seed/s3put`。
- Postgres ストアは専用 CNPG（`synchronous_commit=on`、PgBouncer を介さず primary に直結）。`name` 列は `COLLATE "C"`（チャートが作る）。
- `synchronous_commit=off` の参考値も 1 条件だけ取る（RPO を決めるときの材料。採用はしない）。

**E2**
- `filer.replicas` を 1・2・3 にし、S3 ゲートウェイの `-filer` を複数に向ける。
- 書き込み元は別ノードのクライアント 2 つ以上（同じ bucket と別 bucket の両方）。別 filer からの全件読み取りで整合を確認する。

**E4**
- 64KiB・64MiB・512MiB の層を push/pull。`http.readTimeout` / `writeTimeout` は 600s。dedupe は無効。
- 閾値: push の件/s と MiB/s の両方が、E0 のイメージ push ピーク必要量（11.6 MiB/s、5.8 件/s）の 2 倍を超えるか。

**Postgres TPS（項目 4）**
- 書き込みの多い DB の順（notification → hydra → iam → metering）に、レート制限を通らない直接負荷をかける。既存の `scripts/loadtest-seed/` 配下（`iamauthz`、`notificationworkerfanout` など）を使う。
- 記録: DB 別の TPS（`pg_stat_database` の差分）、primary の CPU、commit 遅延、接続数。分離のトリガ（CPU %、TPS）をここで決める。
- notification の FanOut は受信者数 100 / 1,000 / 10,000 の Project で測る（大規模 Project は未測定）。

## 5. 判断

5.2 の閾値表をそのまま使う。R は 5.3 の値（テナント Bucket を含むピーク約 520 PUT/s・約 91 MiB/s、除くと約 20 PUT/s・約 60 MiB/s）を使うが、**テナント Bucket の前提は根拠が無い**ので、C（実測した合計 req/s）から逆算した「テナント Bucket に許せる req/s」も併記する（5.3 の追記を参照）。帯域は、R_bw × 複製数 ≤ 0.5 × B（B は E1 の 1MiB PUT、複製書き込みを含む）で判定する。

## 6. 記録のしかた

- 結果は scalability-implementation-todo.md の 5 章の該当項目に追記し、5.1 の表を更新する。数字には環境（ノード数、ディスク種別、プロビジョニングした IOPS・スループット）を必ず添える。
- 前提を変えて計算し直したときは、5.3 の表を直す。
- 設計を変える判断（ADR-0092 の改訂など）は、結果をまとめたあとに別途決める。

## 7. fsync テスト（ゲート用）

```python
# fsync.py — 使い方: python3 -I fsync.py /path/on/data/disk/f.dat
import os, time, sys
p = sys.argv[1]; n = 3000
fd = os.open(p, os.O_WRONLY | os.O_CREAT, 0o600); buf = os.urandom(8192); l = []
for i in range(n):
    os.pwrite(fd, buf, (i % 1000) * 8192)
    t = time.perf_counter(); os.fdatasync(fd); l.append((time.perf_counter() - t) * 1000)
l.sort()
print("fdatasync 8KiB ms: p50=%.2f p95=%.2f p99=%.2f max=%.2f => %.0f commits/s"
      % (l[n // 2], l[int(n * .95)], l[int(n * .99)], l[-1], n / (sum(l) / 1000)))
os.close(fd); os.unlink(p)
```

## 8. 未決（実施前に決める）

- 本番のディスク種別とクラウドの選定（§1）。
- テナント Bucket の想定利用（Project あたりの書き込み量）。R の最大の不確かさ。
- 測定の費用上限と実施日。
