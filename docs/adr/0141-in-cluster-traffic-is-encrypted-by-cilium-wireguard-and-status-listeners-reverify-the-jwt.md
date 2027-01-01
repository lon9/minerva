# ADR-0141: クラスタ内通信はCilium透過暗号化（WireGuard）で守り、地位に関わるリスナーはJWTを再検証する

**Date**: 2026-11-20
**Status**: accepted
**Deciders**: lon9

> DES-09（CF-01、`05` D-9）。TLS方針と、JWT再検証の対象は、2026-11-20 にユーザーが選んだ。再検証の実装は別タスク（TODOに記載）。

## Context

Gateway → 内部サービス、サービス間のgRPCは平文である。保護はNetworkPolicy（到達制限）とTraefikのForwardAuth（認証）による。mTLSがあるのは、ワークロードクラスタ → Platformのworkload entryPoint（ADR-0134）だけである。

- 本番のCNIはCilium（ADR-0078〜0088）で、標準NetworkPolicyを基礎にしている。
- 使用リソースを最小にする方針（サービスメッシュのsidecar・コントロールプレーンは重い）。
- 内部サービスは、TraefikがForwardAuthで検証した後に付けるヘッダ（`X-Minerva-Principal-Id` など）を信じて呼び出し元を決める。同じクラスタ内で到達できる別のPodがヘッダを偽れば、なりすませる。到達制限はNetworkPolicyだけである。

## Decision

1. **クラスタ内（ノード間）の通信は、Ciliumの透過暗号化（WireGuard）で暗号化する。** サービスメッシュと内部CAのmTLSは採用しない。アプリケーションの変更は要らず、Ciliumのvaluesで有効にする（`encryption.enabled=true`、`encryption.type=wireguard`）。ローカルのKind（`deploy/dev/cluster/up.sh`）も同じ設定にして、本番と挙動を揃える。
2. **サービス間の相互認証は、この決定では得ない。** 呼び出し元の確認は、従来どおりNetworkPolicyによる到達制限と、リクエストに載るJWT（またはForwardAuthのヘッダ）による。
3. **地位に関わるリスナーは、Traefikのヘッダを信じず、下流でJWTを再検証する（`caller.FromToken`）。** 対象は、呼び出し元の地位そのものが認可の根拠になるリスナーである。
   - Operator向け（`IsOperator`）のRPCを公開するリスナー
   - 信頼済みSA（`IsTrustedSystemService`）だけが呼べるPlatform向けのリスナー（`RequireTrustedSystemService` 系のガードを持つもの）
   - テナント向けのリスナー（principalのRoleBindingをIAM Authzで判定するもの）は、従来どおりForwardAuthのヘッダを使う。判定の根拠がIAM Authzにあるため。

   実装（IMP-69、2026-11-20）: `caller.ReverifyInterceptor` を地位に関わる全リスナーに置いた。ForwardAuthのヘッダは従来どおりハンドラが読み、このインターセプタは「ヘッダが、同じリクエストのBearer JWTと一致する」ことだけを確かめる（principal、Operator、信頼済みSAの名前・グループ。不一致・トークン無しはUnauthenticated）。ヘッダを偽っても、IAMが署名したJWTは偽れない。検証器は `pkg/statusauth` が `<PREFIX>_JWKS_URL` / `_JWT_ISSUER` / `_JWT_AUDIENCE`（ゲートウェイaudience）から作り、3つとも必須（無ければ起動しない）。対象は、ai / application / audit / build / config / database / function / iam / metering / notification（admin と worker）/ organization（元から）/ project / pubsub / registry / release / routing / storage / workloadobs の各admin。notification-workerはingest用のaudienceと別に `NOTIFICATION_WORKER_SERVICE_OPERATOR_*` を持つ。ai-adminは同じlistenerのOperator向けサービスにも掛ける。

## Alternatives Considered

### Alternative 1: 内部CAのmTLS（SPIFFE/SPIRE等）
- **Pros**: サービス単位の相互認証が得られる。
- **Cons**: 証明書の発行・更新の運用と、各サービスのTLS対応が要る。SPIREのコンポーネントも増える。
- **Why not**: 使用リソース最小の方針に対して重い。当面の脅威（ノード間の盗聴）はWireGuardで足りる。

### Alternative 2: サービスメッシュ（Istio / Linkerd）
- **Pros**: mTLSとL7の観測・ポリシーが揃う。
- **Cons**: sidecar（またはambient）のCPU・メモリが全Podに乗る。CiliumのL7（cilium-envoy）と役割が重なる。
- **Why not**: 省リソース方針と衝突する。

### Alternative 3: 見送り（NetworkPolicyと束縛のみ）
- **Pros**: 追加の費用が無い。
- **Cons**: ノード間の平文が残る。
- **Why not**: Ciliumを既に使うので、有効化の費用がほぼ設定だけである。

## Consequences

### Positive
- アプリ変更なしで、ノード間のトラフィックが暗号化される。メッシュ・内部CAの運用が増えない。
- 地位に関わるリスナーは、ヘッダを偽られても通らない（JWTの署名で守られる）。

### Negative
- WireGuardが暗号化するのはノード間の通信である。同じノード上のPod間は暗号化されない。
- サービス単位の相互認証は得られない。
- ノードのカーネルがWireGuardに対応している必要がある。CPU・スループットに多少の費用がかかる（実測は未了）。

### Risks
- マルチクラスタ（ADR-0097）のワークロードクラスタ ↔ Platform間はworkload entryPointのmTLSで守られ、WireGuardの範囲外（クラスタをまたぐ）。有効化後にKindで既存経路が壊れないことを確認する。
- 再検証の対象リスナーの展開が遅れると、ヘッダ信頼の範囲が残る。TODOで追う。
