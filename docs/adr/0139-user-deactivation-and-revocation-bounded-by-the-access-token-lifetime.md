# ADR-0139: 利用者の無効化と権限の取り消しは、アクセストークンの寿命（10分）を上限の遅れとして保証する

**Date**: 2026-11-20
**Status**: accepted
**Deciders**: lon9

> DES-08（CF-13）。許容する遅れと、Organization除外時の扱いは、2026-11-20 にユーザーが選んだ。2026-11-20に accepted。実装は別タスク（TODOのIMP-71）。

## Context

退職・アカウント侵害の際に、人のアクセスを止める手段が足りない。

- 利用者（principal）を無効にするフラグが無い。止めるにはRoleBindingを1つずつ外すしかない。
- アクセストークンはJWTで、各サービスがローカル検証する（ADR-0006）。寿命は10分（`deploy/helm/hydra/values.yaml` の `ttl.accessToken`）、refresh tokenは24時間。発行済みのトークンは寿命が尽きるまで通る。
- Organizationから外してもProjectのRoleBindingが残り、外した人にProjectの権限が残りうる。

## Decision

1. **保証する遅れの上限は10分（アクセストークンの寿命）とする。** 無効化・取り消しの操作から、最大でこの時間は発行済みのトークンが通りうる。10分より短くするための取り消しリスト・毎回のIAM照会は入れない。設計書と運用手順に、この数値を保証値として明記する。
2. **利用者の無効化フラグは、IAMのprincipalに置く。** 判定箇所は、(a) ログイン（device flow・OIDC）、(b) refresh token交換、(c) IAM Authzの `CheckPermission`（拒否）。無効にした時点で新しいトークンは発行されず、既存のトークンは寿命で切れる。(c) により、IAM Authzを通る認可は10分を待たずに拒否できる。
3. **無効化の操作で、そのprincipalのrefresh tokenをHydraで失効させる。** 24時間のrefreshで復活させない。
4. **Organizationからの除外は、そのOrganization配下のProject・Organization scopeのRoleBindingを同時に削除する。** 権限は除外の時点でAuthzから消える。トークンは10分まで残るが、権限は残らない。
5. 信頼済みSA・Operatorの最大10分の遅れも同じ保証値に含める。

## Alternatives Considered

### Alternative 1: 1分以内（短寿命＋取り消しリスト）
- **Pros**: 遅れが小さい。
- **Cons**: 各サービスが取り消しリストを参照する。Redis等の依存と運用が増える。
- **Why not**: 使用リソースを最小にする方針と、退職・侵害の現実的な要件に対して過剰。

### Alternative 2: 毎回IAMへ問い合わせる（即時）
- **Pros**: 遅れが0。
- **Cons**: 全RPCのレイテンシと可用性がIAMに依存する。ADR-0012のローカル検証の利点を失う。
- **Why not**: 同上。

### Alternative 3: Organization除外ではメンバー記録だけを消す
- **Pros**: 変更が小さい。
- **Cons**: RoleBindingが残り、Authzがメンバー表を都度見る例外が増える。
- **Why not**: 権限の実体（RoleBinding）を消すほうが単純で、取りこぼしが無い。

## Consequences

### Positive
- 保証値が数値で決まり、手順書に書ける。
- 既存のJWTのローカル検証を変えない。

### Negative
- 無効化・除外の直後でも、最大10分は発行済みトークンで、IAM Authzを通らない経路（ローカル検証だけの箇所）が通りうる。
- 無効化の実装（フラグ、ログイン・refresh・Authzの判定、Hydra失効、Organization除外時のBinding削除）が別タスクで要る。

## Implementation checklist

- [x] principalの無効化フラグとRPC（`proto/paas/iam`）。無効化の監査記録。（2026-11-20: `users.deactivated_at`、`IamPlatformAdminService.DeactivateUser` / `ReactivateUser`（Operatorのみ、自分自身は不可）、監査 `iam.user.deactivate` / `reactivate`）
- [x] ログイン・refresh・`CheckPermission` での拒否（テスト先行）。（2026-11-20: 全グラントを通るtoken hookで拒否、ログインcallbackでも拒否、iam-authzはキャッシュ前に5秒TTLの無効化集合で拒否）
- [x] 無効化時のHydraのrefresh token失効。（2026-11-20: `HydraClient.RevokeUserSessions`。consentセッション＋トークンとloginセッションを削除）
- [x] Organization除外時のRoleBinding削除（Organization Adminから IAM のtrusted RPCを呼ぶ）。（2026-11-20: Organization Admin → IAM `RemovePrincipalFromOrganization` → Project Platform `ListProjectIdsByOrganization`。RoleBindingに加えてグループ所属も消す。除外→削除の順で、削除に失敗したら `UNAVAILABLE`、再実行で収束）
- [x] `docs/guides/RUNBOOK.md` に退職・侵害時の手順と保証する10分を書く。（2026-11-20: 「Offboarding a person or a compromised account」）
