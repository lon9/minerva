# ADR-0002: Edge GatewayにTraefikを採用

**Date**: 2026-09-04
**Status**: accepted
**Deciders**: lon9

## Context

外部からの唯一のエントリポイントとなるAPI Gatewayの実装を選定する必要があった。Gatewayの責務はAuthN（OIDC/JWT検証）・TLS終端・rate limitに限定し、AuthZは各Control Plane Service側（IAM Authzへの問い合わせ）で個別に判断する方針のため、Gateway自体は薄い実装で十分という制約がある。また将来的なMCP Adapter（SSE/Streamable HTTP）のストリーミング応答の素通しや、サービスメッシュ導入（未決定）を先送りしても支障がないことも要件だった。

## Decision

Edge GatewayにTraefik（Kubernetes Gateway API / IngressRoute CRD）を採用する。

## Alternatives Considered

### Alternative 1: Kong
- **Pros**: プラグインが豊富
- **Cons**: 管理DB/Admin APIの運用コストが高い
- **Why not**: AuthN+TLS+rate limitのみという薄い要件に対して機能・運用コストが過剰

### Alternative 2: Envoy直書き
- **Pros**: 最も柔軟な設定が可能
- **Cons**: xDS設定コストが高い
- **Why not**: 低運用コスト優先の方針と逆行する。サービスメッシュ導入を決めた時点で再検討する

### Alternative 3: grpc-gatewayによる自前実装
- **Pros**: 依存を増やさない
- **Cons**: TLS証明書更新・rate limit・HTTP/2アップグレード処理を自作する必要がある
- **Why not**: 運用負荷がむしろ増える

## Consequences

### Positive
- CRD（IngressRoute/Middleware）による宣言的設定で運用コストが低い
- gRPC/gRPC-Web/HTTP2をネイティブサポートし、既存の通信パターン設計とそのまま整合する
- SSE/Streamable HTTPのようなストリーミング応答を素通しできるため、MCP Adapterのエンドポイントも同じTraefikインスタンスに別ルートとして収容できる
- サービスメッシュ導入を後回しにしても、Traefikはエッジに立ち続けるだけで大きな作り直しが不要

### Negative
- OSS版TraefikにはJWT検証のネイティブミドルウェアがないため、`ForwardAuth`ミドルウェアからIAM Authzの検証エンドポイントへ委譲する追加実装が必要（[ADR-0006](0006-hydra-jwt-access-token-strategy.md)参照）

### Risks
- ForwardAuthの呼び出し先（IAM Authz）が単一障害点化する。fail-closed方針とIAM Authzの冗長化で緩和する（[ADR-0012](0012-fail-closed-authz-with-node-agent-fallback.md)参照）
