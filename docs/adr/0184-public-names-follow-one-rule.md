# ADR-0184: 公開する名前を、種類ごとに1つの規則へ揃える

**Date**: 2026-12-25
**Status**: accepted
**Deciders**: lon9, Claude

## Context

最初のリリースの後は、APIのフィールド、権限キー、CRDの値、CLIのフラグを変えると、利用者のスクリプト、SDKのコード、独自ロールが動かなくなる。リリース前の確認で、サービスごとに書き方が違う所が7つ見つかった（[production-deployment-units.md](../guides/production-deployment-units.md) 4.1章）。どれも誤りではないが、利用者は名前を規則から推測できない。利用者がまだいない今なら、互換の仕組みなしで直せる。

## Decision

1. **権限キー**は `<service>.<resourceの複数形>.<verb>` とする。verbは `read`、`create`、`update`、`delete` を使い、当てはまらない操作だけ操作名（`invoke`、`rotate`、`exec`）を使う。`write`は中身のデータを置く操作（`storage.data.write`など）に限る。詳細は [iam-service-design.md](../design/iam-service-design.md) 9.1節。
2. **監査ログの`action`** も1と同じ綴りにする。拒否された呼び出しは、足りなかった権限キーがそのまま`action`になる。綴りが違うと、`action`で絞り込んだ時に成功か拒否の片方しか出ない。
3. **時刻のフィールド**（`google.protobuf.Timestamp`）は `_time` で終える。
4. **識別子のフィールド**は `<種類の正式名>_id`（`kv_store_id`、`custom_domain_id`）とする。名前が識別子のものは `<種類>_name` とする。
5. **`Delete<種類>` は `Delete<種類>Response` を返す**。消したものを返す場合は、その中のフィールドに入れる。
6. **進行中の状態**は、どのリソースも [ADR-0136](0136-resources-report-one-common-status-and-a-single-terminal-state-rule.md) の `ResourceStatus` で返す。
7. **CRDの列挙値**はPascalCaseにする。ほかの仕組みが決めた語彙（HTTPメソッド、PostgreSQLの版と拡張の名前（`vector`）、プラン名の`db.nano`、Valkeyのeviction policy、GitHubの`repositorySelection`）は、その仕組みの綴りのままにする。
8. **CLIの同じ名前のフラグ**は、同じ意味と同じ形式の値を取る。期間は `--start` / `--end`（UTCの日付かRFC 3339の時刻）、さかのぼる長さは `--since`（`36h`、`7d`）とする。
9. **CLIの`-o json` / `yaml`** は、標準出力に1つの文書だけを出す。1件はオブジェクト、一覧は配列で、`--wait`などのフラグで形を変えない。詳細は [cli-sdk-design.md](../design/cli-sdk-design.md) 7章。

1と2は`pkg/rbac/naming_test.go`、3〜5は`pkg/protonaming/shape_test.go`、7は`apis/paas/v1beta1`のテストが検査する。6と8は、レビューで見る。9は、標準出力へ直接書く所を両CLIの`rootcmd`のテストが見張り、残りはレビューで見る。

## Alternatives Considered

- **そのままにする**: 動作に問題は無く、作業も要らない。リリース後は直せないので採らない。
- **読み取りを`get`と`list`に分ける**: 「一覧だけ許す」ロールを作れる。ただし、どの基本ロールも両方を必ず一緒に持っていて、使い道が無い。キーの数も増えるので採らない。
- **変更を`write`の1つにまとめる**: キーは減るが、「更新だけ許す」ロールを作れなくなる。今できている制限が緩むので採らない。
- **監査ログの`action`は変えない**: 以前の設計書は、権限キーとは別の綴りにすると決めていた。権限キーだけを複数形にすると、今は同じ名前で出ている成功と拒否（`iam.role.create`など）が分かれるので、改めた。

## Consequences

- 独自ロール、SDK、CLI、サンプルは、名前を規則から推測できる。規則に合わない名前を足すとテストが落ちる。
- `write`だけだったサービス（Application、Build、Config、Function、Release、Storage、AI、通知の宛先、監査ログの保持）は、作成と更新を別々に許可できる。基本ロールが持つ範囲は変わらない。
- 読み取りを`read`にまとめたので、`pubsub.subscriber`と`pubsub.publisher`は、名前で探すための一覧に加えて、1件の取得もできる。
- 開発環境に残っている古い権限キー、ロール、CRは読めない。`init-catalog`をやり直し、CRは作り直す。
- 過去のADRと実装記録は、当時の名前のまま残す。
