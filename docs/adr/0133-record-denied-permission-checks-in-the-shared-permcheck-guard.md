# ADR-0133: 認可拒否の監査記録は共通ガード`permcheck.Require`で対象Projectに`denied`として残す

**Date**: 2026-11-11
**Status**: accepted
**Deciders**: lon9

## Context

audit-log-designの方針は「認可の拒否はハンドラが`outcome=denied`で記録する」。実際に記録していたのは IAM Admin・Project・Registry のトークン発行だけで、`permcheck.Require`を使う PubSub / Storage / Database / Application / Build / Release / Config / Function / Routing は拒否を残さなかった。別クラスタの Project B を探る A の主体が拒否された証跡が、B の持ち主の監査ログに出ない（multi-cluster-helm TODO「負の検証」で確認、2026-11-11）。

[ADR-0094](./0094-registry-token-denied-audit-attribution-and-subject-claim.md)は Registry について、拒否を対象Projectに帰属させ、書き込み量はクライアント側の集約で抑えると決めた。同じ論点（偽の`project_id`、書き込み量）が全サービスにある。

既存の事実: `pkg/auditlog`のクライアントは(project, actor, action)単位で`denied`を窓（既定60秒）内に1件へ集約する（`denied.go`）。`auditlog.ValidProjectID`は UUID 形でない id を弾く。

## Decision

1. **記録は`permcheck.Require`の任意オプション`WithDeniedAudit(recorder)`で行う。** 各サービスは自分の`requirePermission`でそのサーバーのレコーダーを渡す。Require の呼び出し側の分岐は増えず、記録漏れが起きにくい。
2. **記録するのは「権限が無い」と判定されたときだけ。** 許可、認可基盤の障害（`ErrCheckFailed`）、サービス未有効（FailedPrecondition）、呼び出し元不明は記録しない。
3. **対象Projectに記録する。** 拒否された呼び出し元が選べる`project_id`は`auditlog.ValidProjectID`を満たすときだけ記録し（小文字化して保存）、任意の scope へ書けないようにする（Project Service の`recordDeleteAttempt`と同じ規則）。
4. **action は権限キー**（例 `pubsub.topics.create`）、`resource_*`は空。RPC名ではなく「何の権限が足りなかったか」を残す。
5. **書き込み量は新しい仕組みを作らず、`pkg/auditlog`の`denied`集約と`source_service`単位のレート制限に任せる**（ADR-0094 決定3と同じ）。
6. **既に自前で`denied`を記録するサービス（IAM Admin / Project / Registry）には付けない**（二重記録を避ける）。レコーダーを持たなかった Workloadobs / Metering / AI は`WithAuditRecorder`等を足して対象にした。監査の照会サービス（audit）も読み取り系を対象にした。ただし`UpdateRetentionPolicy`は自前で`denied`を記録するため、ガードの記録を付けない。

## Alternatives Considered

### Alternative 1: 各サービスのハンドラで拒否を個別に記録する
- **Cons**: RPC数だけ記録箇所が増え、新しいRPCで漏れる。
- **Why not**: 共通ガードに一本化すれば漏れない。

### Alternative 2: 拒否は記録せずメトリクスだけにする
- **Cons**: 他Projectを探る試行の証跡が持ち主に残らない。
- **Why not**: ADR-0094 Alternative 2 と同じ理由。

## Consequences

### Positive
- 全テナント向けRPCの拒否が対象Projectの監査ログに`denied`で出る。
- 新しいRPCは`requirePermission`を通す限り自動で記録される。

### Negative
- 偽の`project_id`への書き込みは完全には防げない（形の検証、集約、レート制限、保持期間で抑える。ADR-0094と同じ許容）。
- 集約状態はプロセス内なので、再起動やレプリカごとに重複しうる（許容）。

### Risks
- 読み取り系RPCの拒否も記録するため、拒否が多い環境で`denied`が増える。集約窓で1件/分/(actor, action, project)に抑える。
