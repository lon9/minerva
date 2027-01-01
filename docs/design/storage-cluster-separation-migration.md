# Storage クラスタ分離: 旧データの移行設計

状態: 設計（2026-12-05）。実装・実機の確認は未着手。前提のスパイクと結果は
[multi-cluster-helm-implementation-todo.md](../todo/multi-cluster-helm-implementation-todo.md) の
「Storage（SeaweedFS）を別クラスタに置くスパイク」を参照。

## 1. 結論

置き場所を増やして総量を伸ばす「セル化」は [ADR-0148](../adr/0148-storage-cells-assign-each-bucket-to-one-of-several-seaweedfs.md)（accepted）。この文書は、既存データを別の置き場所へ移す場合の手順である。

- **リリース前は移行そのものが要らない。** 本番データがまだ無い（AGENTS.md の互換方針。データ移行・
  backfill のコードは書かない）。最初から分離した構成で入れれば足りる。移行が要るのは「Platform の
  SeaweedFS に本番データが入った後で、分離へ切り替える」場合だけ。
- その場合も**移行用のコードは書かない**。既存のツール（rclone、SeaweedFS 標準の `filer.sync`）と
  切り替え手順（RUNBOOK）で済ませる。この文書は、その手順と、手順を決めるために確かめるべき点を定める。
- 推奨: **`weed filer.sync` で事前同期 → 書き込みを止めて最終差分 → 設定を切り替え**。
  `filer.sync` が使えない場合の代替は rclone（ただしテナントバケットの版履歴が失われる。§3）。

## 2. 移行対象

Platform の SeaweedFS にある、**設定ではなくデータ**のもの。

| 対象 | 実体 | versioning | 失ったときの影響 |
|---|---|---|---|
| テナントバケット | `bkt-<uid>`（Bucket CRD の物理名） | **有効**（作成時に有効化、無効化する API は無い） | 利用者データの消失。版履歴も含む |
| `sys-registry-blobs` | zot のイメージ blob | 無効（zot の GC が消すため） | 既存の Release が pull できない。再ビルドで代替可だがダイジェストが変わる |
| `sys-database-backups` | CNPG の barman（ベースバックアップと WAL） | 無効 | PITR の窓が切れる |
| `postgres-backups` | Platform の Postgres のバックアップ（静的鍵） | 無効 | 同上（Platform の DB） |
| Build ログ等の `sys-*` | 各サービスの system bucket | 無効 | 閲覧不能になるが再生成は不可 |
| 監査アーカイブ | Project ごとのテナントバケット（`bkt-*`。上書き不可の担保にバージョニングを使う。ADR-0065） | **有効** | 監査の証跡の消失。版履歴も含む |

設定として別に持つもの（データ移行ではなく**同じ値を新しい側にも置く**）:
`seaweedfs-s3` Secret（管理者鍵と STS 署名鍵。同じにしておくと storage-admin / storage-controller の
Secret を変えずに済み、発行済みの短期資格情報も有効のまま）。

移行しないもの: オフクラスタの複製（ADR-0137。バックアップの宛先は別）、Bucket CRD（Platform の k8s に
あり、物理名は同じまま使う）。

## 3. 方式の比較

| 方式 | 版履歴 | 無停止の度合い | 新しい露出 | 評価 |
|---|---|---|---|---|
| A. rclone（S3 層。backup-replicator と同じイメージ） | **失う**（最新版だけ。`--s3-versions` で読めても同じ版 ID・時刻では書けない。**未検証**） | 事前コピー＋最終差分で短い停止 | なし（S3 口だけ） | テナント以外のバケットには十分 |
| B. `weed filer.sync`（filer 層） | **保つ見込み**（`.versions` 配下と拡張属性をそのまま写す。**未検証**） | 継続同期なので最終差分が小さい | 両 filer の gRPC（既定 18888）を相互に届かせる。TLS/認証を要する | 推奨。ただしスパイクで確認してから |
| C. ボリューム丸ごと（PVC のスナップショット/複製） | 保つ | 停止が長い | なし | 小さい環境の最終手段。master・volume・filer(leveldb) を同じ時点で揃える必要 |

テナントバケットの版履歴を残すかが分かれ目。**残す必要があれば B、残さなくてよければ A で全体を揃える**。
これは製品の判断（利用者に「移行で履歴が消える」と言ってよいか）で、技術だけでは決められない。

## 4. 切り替え手順（推奨: B）

前提: 新しい Storage クラスタに SeaweedFS が入っていて、`seaweedfs-s3` Secret が同じで、Platform と
ワークロードクラスタから届く（`allow-egress-storage` などは別途。移行とは独立の設定）。

1. **事前同期（無停止）**: 旧 → 新へ `filer.sync` を `/buckets` 全体に対して常時動かす。
   新側は**空のまま**にしておく（手順 2 の前に Bucket の reconcile を新側へ走らせない）。
2. **書き手を止める**（短い窓）。順序に意味がある:
   1. `storage-controller` を 0 にする。向き先を変える前に動かすと、新側に**空のバケット**を作り、
      旧側の削除ファイナライザとも競合しうる。
   2. 公開 S3（Traefik の `storage-s3` と `workload-storage-s3`）に 503 を返す router を一時的に置く。
      旧側への書き込みを塞ぐ。
   3. zot を 0、build-controller / audit-admin の書き込みとバックアップ系 CronJob（backup-replicator 等）を
      suspend。CNPG の WAL アーカイブは止められないが、再試行されるので短い窓なら PVC に溜まるだけ。
3. **最終差分と検証**: `filer.sync` の遅延が 0 になるのを待つ。バケットごとにオブジェクト数・合計サイズを比べ、
   テナントバケットは `ListObjectVersions` の版数も比べる。サンプルのハッシュ照合。
4. **設定を切り替える**（1 回の変更セットにまとめる）: `storage-controller` の `s3.endpoint`、storage-admin の
   `sts.endpoint`、Traefik の 2 つの upstream、zot の `s3.regionEndpoint`、postgres・orchestrator・
   build-admin・build-controller・audit-admin・backup-replicator の endpoint
   （一覧は同スパイク節の「S3 endpoint を持つ利用者の洗い出し」）。
5. **再起動が要るもの**: zot（ConfigMap だけの変更では Pod が再起動されない）と、`EnsureSystemBucket` を
   起動時 1 回しか呼ばない registry-admin（旧データがあるのでバケットは既にあるが、確認のため再起動）。
   storage-controller は 1 に戻す。Traefik を更新すると 8000/8001/4444 の port-forward が落ちる（dev のみ）。
6. **DB のバックアップを再アンカーする**: 切り替え後すぐに新しいベースバックアップを取る。窓の前後の WAL が
   連続している保証は、同期が完全だったかに依存するので、切り替えをまたぐ PITR は期待せず、新しいベース
   バックアップからの窓を正とする。
7. **旧ストアを読み取りのみで残す**（保持期間を決める）。書き込みは新側に入るので、旧側へ戻す（ロールバック）
   と新側の書き込みが消える。戻すなら新 → 旧の逆同期が要る。保持期間が過ぎたら旧側の PVC を消す。

## 5. 検証して決めること（スパイク）

| # | 確かめること | 判断 |
|---|---|---|
| S1 | kind で `filer.sync` がクラスタをまたいで動くか（gRPC の到達、TLS の要否）。`.versions` と、バケットの versioning/lifecycle 設定（filer の拡張属性）が新側で効くか。bucket CRD の物理名のまま STS セッションの制限（自バケットのみ）が効くか | B を採るか |
| S2 | rclone で versioned バケットを移すと何が落ちるか（版数、`LastModified`、タグ、ACL） | A の許容範囲 |
| S3 | 切り替えをまたぐ barman の PITR（旧窓の復元が新ストアから通るか） | 手順 6 の注意が要るか |
| S4 | 所要時間とスループット（`filer.sync` の同期速度、最終差分の窓の長さ）。規模の目標が未決なので、実データ量が決まってから | 窓の許容 |

## 6. 判断が要ること

1. **移行が必要になる時期を想定するか。** リリース前に分離を採るなら、この移行は不要（§1）。
   採らないで後から切り替えるなら、S1〜S4 を先にやる価値がある。
2. **テナントバケットの版履歴を移行で残すか**（§3）。
3. **窓（書き込み停止）の許容時間。** 規模が決まるまで数値は置けない。

## 7. 落とし穴（スパイクで見つかったもの）

- 向き先だけ変えると、旧データは新側に**無い**（旧データを書いたオブジェクトは 404）。zot のカタログは空になる。
- `EnsureSystemBucket` は registry-admin の起動時に 1 回だけ。新しいストアにバケットを作るには再起動が要る。
- zot の `s3.regionEndpoint` の変更は Pod を再起動しない。
- Traefik の動的設定の変更は反映まで約 25 秒かかる（file provider の watch）。切り替えの確認はそれを待つ。
