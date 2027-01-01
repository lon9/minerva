# ADR-0014: ブラウザ↔GatewayのAPI通信にConnect Protocolを採用

**Date**: 2026-09-04
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[control-plane-architecture.md](../architecture/control-plane-architecture.md) 4.1章でEdge GatewayにTraefikを採用済みだが、TraefikにはEnvoyのようなgRPC-Web⇄gRPC変換のネイティブミドルウェアがない。Web Console（[ADR-0013](0013-react-vite-spa-for-web-console.md)）はブラウザから直接Control Plane ServicesのAPIを呼び出す必要があり、通信プロトコルの選定が必要。

## Decision

Control Plane ServicesのGo実装は [`connectrpc.com/connect`](https://connectrpc.com/) でハンドラを提供し、ブラウザ側は同じprotoからbuf生成した `@connectrpc/connect-web` クライアントを使う。詳細は [web-console-design.md](../design/web-console-design.md) 4章を参照。

**適用範囲**: 本決定が対象とするのは、**外部（Gateway経由）に公開するサービスのハンドラ**である。以下は対象外とする。

- IAM Authz Node AgentがUnix Domain Socketでローカル公開するインターフェース（[ADR-0010](0010-unix-domain-socket-for-node-agent.md)）と、それを叩く `pkg/authz` クライアント: ブラウザから到達しない同一ノード内通信であり、素のgRPCのままとする。Connect化の利点（プロトコル自動判別）がなく、実装済みコードを変更する理由がない。
- Traefikから呼ばれるForwardAuthエンドポイント: RPCではなく素のHTTPエンドポイントとして実装済み（`services/iam/authz/forwardauth`）。
- IAM Authz本体の `IamAuthzService`（`cmd/iam-authz` でgRPC公開済み）: 内部サービスおよびNode Agentからのみ呼ばれるホットパスであり、Gateway経由でブラウザに公開しない。ブラウザから直接呼べる構成にすると、リクエストパラメータの `Principal` を差し替えて他principalの権限を照会できてしまう（[web-console-design.md](../design/web-console-design.md) 9章）。

**本決定に伴う既存構成の変更**: 現在の `buf.gen.yaml` は `protoc-gen-go` / `protoc-gen-go-grpc` のみを実行している。本決定により、サーバ側に `protoc-gen-connect-go`、ブラウザ側に `@bufbuild/protoc-gen-es` / `@connectrpc/protoc-gen-connect-es` の追加が必要になる（「TypeScript向けpluginを足すだけ」では済まず、サーバ側の生成物とハンドラ登録方法も変わる）。IAM AdminのCRUDロジックは現状 `services/iam/admin` の素のGo型として実装されており、gRPC生成インターフェースに未束縛であるため、この切り替えの影響はサーバ公開層の新規実装に限られる。

## Alternatives Considered

### Alternative 1: grpc-web + Envoyサイドカー/プロキシ
- **Pros**: 標準的なgRPC-Web実装であり事例が多い
- **Cons**: gRPC-Web⇄gRPC変換のために新規コンポーネント（Envoy）を追加運用する必要がある
- **Why not**: [control-plane-architecture.md](../architecture/control-plane-architecture.md) 4.1章の「Gatewayの責務を薄く保つ」方針と逆行し、Traefik採用の判断根拠（サービスメッシュ導入を先送りしても支障がない軽量構成）を損なう

### Alternative 2: grpc-gatewayによるREST変換
- **Pros**: protoからREST/OpenAPIを生成でき、ブラウザ以外（外部連携等）からも扱いやすい
- **Cons**: REST変換用のannotationやgatewayコード生成の追加管理コストが発生する。protoベースの型付きクライアントをそのままフロントエンドに持ち込めない
- **Why not**: [control-plane-architecture.md](../architecture/control-plane-architecture.md) 4.1章で既にgrpc-gateway自前実装は「TLS証明書更新・rate limit等を自作することになり運用負荷が増える」として却下されている。REST変換用途に限定しても同種の追加実装コストは残る

## Consequences

### Positive
- Traefikは特別な変換ミドルウェアを持たず、通常のHTTPリバースプロキシとしてConnectのリクエストを素通しできる
- 同一のGoハンドラがgRPC（CLI/SDK向け）・gRPC-Web・Connect（ブラウザ向け）の3プロトコルを自動判別して処理するため、バックエンド側のAPI実装は1つで済む
- 既存の `buf.gen.yaml`（proto lint/breaking-change検知/コード生成の統一管理）にTypeScript向けpluginを追加することで、CLI/SDKと同じprotoからフロントエンドの型付きクライアントを生成できる（proto定義そのものは変更不要。追加が必要なpluginはDecisionの「本決定に伴う既存構成の変更」を参照）

### Negative
- Connect-RPCというEnvoy/Google標準以外のOSSへの依存が増える（ただしgRPC/gRPC-Webとワイヤレベルで互換性があり、将来他プロトコルへ切り替える場合もサーバ実装の大幅な作り直しは不要）
- ブラウザ向けConnectクライアントは `Connect-Protocol-Version` 等のカスタムヘッダを必ず送るため、**クロスオリジン構成にした瞬間にCORSプリフライトが必須**になる。ForwardAuthは `Authorization` の無いリクエストを一律401にする fail-closed 実装（[ADR-0012](0012-fail-closed-authz-with-node-agent-fallback.md)）であり、プリフライトはそこで落ちる。この制約からWeb Consoleは同一オリジン配信を前提とする（[web-console-design.md](../design/web-console-design.md) 4.1章）

### Risks
- サービスメッシュ導入（[control-plane-architecture.md](../architecture/control-plane-architecture.md) 10章、未決定）でmTLS基盤が入る場合、Gateway↔内部サービス間の通信方式が変わりうるが、Connect Protocol自体はトランスポート非依存のため影響は限定的
