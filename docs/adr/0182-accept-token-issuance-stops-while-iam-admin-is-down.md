# ADR-0182: iam-adminの停止中はトークンの発行と更新が止まることを受容する

**Date**: 2026-12-23
**Status**: accepted
**Deciders**: lon9, Claude

## Context

レビュー指摘REL-004。Hydraはトークンを発行・更新するたびに、iam-adminの`token-hook`を呼ぶ。iam-adminが止まるとhookが失敗し、Hydraはトークンを出さない。

2026-11-19のKindの確認では、iam-adminを止めても、有効な10分のアクセストークンを持つ呼び出しは通った。しかし新しいログインと更新は止まり、最長でトークンの残り時間の後に、利用者とサービスの全呼び出しが止まる（[review-followup-implementation-todo.md](../todo/review-followup-implementation-todo.md)）。

## Decision

受容する。iam-adminが止まっている間は、トークンを発行しない。可用性はiam-adminを2 replica以上にし、PodDisruptionBudgetを置いて確保する。

## Alternatives Considered

### hookの失敗時に、既存のクレームのまま発行する
- **Pros**: iam-adminが止まっても、ログイン済みの利用者は使い続けられる。
- **Cons**: 停止中は、利用者の無効化と権限の取り消しがトークンに反映されない。失敗を成功として扱う経路が増える。
- **Why not**: 失効の遅れを10分以内にする決定（[ADR-0139](0139-user-deactivation-and-revocation-bounded-by-the-access-token-lifetime.md)）を崩す。

## Consequences

### Positive
- 失効は常にhookを通る。経路が増えない。

### Negative
- iam-adminの停止が10分を超えると、全体の呼び出しが止まる。
- CLIは`minerva auth login`を促すが、再ログインでは直らない。

### Risks
- 本番でreplicaを1にすると、更新や節の停止のたびに当たる。iam-adminの停止はアラートで知る。
