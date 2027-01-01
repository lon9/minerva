# ADR-0006: Hydraのaccess token戦略に`jwt`を採用

**Date**: 2026-09-04
**Status**: accepted
**Deciders**: lon9

## Context

トークンの発行・検証をOry Hydraに委譲する設計において、access tokenの戦略として`opaque`（デフォルト）と`jwt`（自己完結型）のいずれかを選ぶ必要があった。GatewayはHydraのJWKSエンドポイントでトークンを検証する想定であり、Hydra Admin API（`introspect`等）はIAM AdminのPodラベルからのみ到達可能に閉域化する方針（7章）と両立させる必要がある。

## Decision

Hydraのaccess token戦略として`jwt`を採用する。JWTに含めるclaimは`principal_type`/`principal_id`と標準claim（`iss`/`aud`/`exp`/`iat`/`jti`）のみとし、`project_id`や解決済み権限（`permission_key`等）は含めない。IAM Adminのtoken hookで`principal_type`・内部UUIDの`principal_id`を明示的に注入する。

## Alternatives Considered

### Alternative 1: `opaque`戦略（デフォルト）
- **Pros**: トークン自体にペイロードを持たないためトークンサイズが小さい。即時失効がしやすい
- **Cons**: 検証のたびにHydra Admin APIの`introspect`エンドポイント呼び出しが必須になる
- **Why not**: `introspect`はIAM AdminのPodラベルからのみ到達可能に閉域化された特権APIであり、GatewayからここへNetworkPolicyを緩和して到達させる新たな経路を作る必要が生じる。`jwt`戦略ならGatewayは公開JWKSエンドポイントのみでステートレスに検証できる

## Consequences

### Positive
- GatewayはHydra Admin APIへの新たな到達経路を作らずに、公開JWKSエンドポイントのみでステートレスに検証できる
- 認可は常に`CheckPermission`への都度問い合わせに一本化され、JWTにはidentityのみを載せるため、RoleBinding変更時の権限陳腐化を避けられる

### Negative
- **既知のトレードオフ: 即時失効ができない**。JWTは自己完結型のため、ServiceAccountの`client_secret`漏洩やUser緊急停止時にHydra側でOAuth2 Clientを無効化しても、発行済みaccess tokenはTTLが切れるまで有効であり続ける

### Risks
- 露出窓はTTL分だけ残る。対策としてaccess token TTLを短く設定する（目安5〜15分）。この対策は明示的に受け入れたトレードオフであり、AuthZ側（権限の失効）はRedisで即時無効化されるため別軸として扱う（[ADR-0011](0011-two-tier-cache-invalidation.md)参照）
