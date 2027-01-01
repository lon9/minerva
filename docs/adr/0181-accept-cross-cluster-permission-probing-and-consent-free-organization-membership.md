# ADR-0181: 別クラスタのProjectの権限照会と、同意なしのOrganization追加を受容する

**Date**: 2026-12-23
**Status**: accepted
**Deciders**: lon9, Claude

## Context

レビュー指摘のうち2件は、直すかどうかが方針の判断だった。

- **SEC-010**: ワークロードクラスタのクライアント証明書を持つ側は、`CheckPermission` / `CheckPermissions`で、別クラスタに配置されたProjectについても権限の有無を問い合わせられる。
- **SEC-021**: Organizationのownerは、相手の同意なしに利用者をメンバーへ追加できる。

## Decision

1. **SEC-010は受容する。** 呼び出し元クラスタとProjectの配置は照合しない。
2. **SEC-021は受容する。** 招待と承諾の仕組みは作らない。除外時にRoleBindingを削除する（[ADR-0139](0139-user-deactivation-and-revocation-bounded-by-the-access-token-lifetime.md)）のは変えない。

## Alternatives Considered

### 認可で呼び出し元クラスタとProjectの配置を照合する（SEC-010）
- Traefikが証明書の名前を渡し、Projectの配置クラスタを状態イベントでIAMのDBへ写して、認可で比べる。
- **Pros**: 証明書が漏れても、他のクラスタのProjectは何も分からない。
- **Cons**: 認可の経路に照合が増える。今は状態が変わったProjectだけがイベントを出すので、作成時にも出す必要がある。イベントが遅れると、作ったばかりのProjectがワークロード側で拒否される。
- **Why not**: 漏れた証明書で分かるのは権限の有無だけで、操作はできない。そのために認可の止まり方を1つ増やさない。

### 招待と承諾（SEC-021）
- **Pros**: 望まないOrganizationに加えられない。
- **Cons**: 招待の状態、承諾のRPC、3つのSDK、CLI、Consoleの変更が要る。
- **Why not**: 追加されても利用者の権限は広がらない。初回リリース前に必要な範囲ではない。

## Consequences

### Positive
- 認可の経路と、メンバー追加のAPIは単純なまま。

### Negative
- クラスタ証明書が漏れると、他のクラスタのProjectの権限の有無まで分かる。
- 利用者は、知らないOrganizationに追加されうる。

### Risks
- クラスタ証明書は、クラスタを外すときと漏えいが疑われるときに入れ替える。
- 同意が必要という要求が利用者から出たら、招待と承諾を入れる（互換は要らない）。
