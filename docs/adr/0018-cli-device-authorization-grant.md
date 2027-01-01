# ADR-0018: CLIのユーザー認証にOAuth2 Device Authorization Grantを採用

**Date**: 2026-09-05
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[control-plane-architecture.md](../architecture/control-plane-architecture.md) 2章で定義したClient Layer（CLI/SDK/Web Console）のうち、Web Console（ブラウザ）はAuthorization Code + PKCE（[web-console-design.md](../design/web-console-design.md) 5章）で認証する設計が既にある。CLI/SDKの設計（[cli-sdk-design.md](../design/cli-sdk-design.md)）を進めるにあたり、ネイティブバイナリであるCLIに同じ方式をそのまま適用してよいかを検討する必要がある。

Authorization Code + PKCEをCLIに適用する場合、ブラウザの認可コールバックを受け取るために以下のいずれかが必要になる。

- ローカルにHTTPサーバーを一時的に立ち上げ、`redirect_uri`を`http://localhost:<port>/callback`にする（`gcloud auth login`、AWS CLI SSOなどが採用）
- カスタムURIスキーム経由でOSにコールバックさせる（デスクトップアプリ向けの方式で、CLIとは相性が悪い）

しかしminervaのCLIは、SSH接続先やコンテナ内などブラウザを直接開けない環境（ブラウザレスホスト）での利用も想定する必要がある。ローカルHTTPサーバー方式は、ブラウザとCLIが同一マシン上にあることが前提であり、この想定と衝突する。また、[iam-service-design.md](../design/iam-service-design.md) 3章で決定済みの「access token TTLは短く（5〜15分目安）、refresh tokenで更新し続ける」という戦略は、Webブラウザのタブより遥かに長く生存するCLIセッション（日をまたいで動くCI/CDジョブ等）にも同様に当てはまる。

## Decision

CLIのUser認証には **OAuth2 Device Authorization Grant（RFC 8628）** を採用する。

1. `minerva auth login`実行時、CLIはHydraのdevice authorization endpointに対してdevice codeを要求し、`user_code`と検証用URL（例: `https://<gateway>/device`）をターミナルに表示する
2. ユーザーは別デバイス・別タブでそのURLを開き、（Hydraのlogin/consent provider = IAM Admin、[iam-service-design.md](../design/iam-service-design.md) 7章の既存フローで）ログインし`user_code`を入力する
3. CLIはその間、トークンエンドポイントを`polling_interval`に従ってポーリングし、ユーザーの認可完了後にaccess token/refresh tokenを受け取る
4. ServiceAccount認証は既存方針どおりClient Credentialsグラントを使用し、本ADRの対象外（[cli-sdk-design.md](../design/cli-sdk-design.md) 4章）

CLIはこのフローに専用の**public OAuth2 client**（`client_secret`なし、Web Console用とは別クライアント登録）としてHydraに登録する。

## Alternatives Considered

### Alternative 1: Authorization Code + PKCE + ローカルloopbackサーバー
- **Pros**: Web Consoleと全く同じ認可フロー実装を流用できる。ユーザー体験は「ブラウザが自動で開き、閉じれば完了」で一般的なCLIログイン体験（`gcloud`、AWS CLI）に近い
- **Cons**: CLI実行環境とブラウザが同一マシン上にあることが前提。SSH先・コンテナ内・CI環境等のブラウザレスホストでは機能せず、結局device flow相当のフォールバックが別途必要になる。ローカルポートの一時バインドはポート衝突やファイアウォール越しの動作保証が環境依存になる
- **Why not**: ブラウザレスホストを最初から主要な利用シナリオの1つとして想定しており、2つの認可フローを併存させるコストに見合わない

### Alternative 2: ServiceAccount（Client Credentials）のみをサポートし、User認証はCLIでは提供しない
- **Pros**: 実装がClient Credentialsグラントのみで完結し、最も単純
- **Cons**: `gcloud`/`aws`/`kubectl`同様、対話的に使う個人ユーザーが自分のUser権限でCLIを使えないのは利用シナリオとして欠落が大きい。RoleBinding付与状況の確認や日常的な運用操作をServiceAccountの発行だけに頼らせるのは現実的でない
- **Why not**: User向けCLIログインは明確なユースケースがあり、YAGNIの対象ではない

## Consequences

### Positive
- ブラウザとCLI実行環境が分離した環境（SSH先、コンテナ、リモート開発環境）でも一貫した1つのログイン体験を提供できる
- Web ConsoleのAuthorization Code + PKCEフローとは完全に独立したクライアント登録・フローになるため、CLI側の実装変更がWeb Console側の認証設計（[ADR-0015](0015-spa-token-storage-without-bff.md)含む）に影響しない

### Negative
- Web Consoleと異なる認可フローをHydra上にもう1系統持つことになり、Hydraクライアント登録・ドキュメント・E2Eテストの対象が増える
- Device flowはユーザーが表示された`user_code`を別画面で手入力する必要があり、ブラウザが同一マシン上にある一般的な開発者体験としてはAuthorization Code + PKCE + loopbackよりも一手間多い

### Risks
- Ory HydraのDevice Authorization Grant対応バージョン（v2.2以降）を前提とする。[deploy/dev/compose/hydra/hydra.yml](../../deploy/dev/compose/hydra/hydra.yml)は本ADR時点でHelmチャートに未接続（Phase 8で接続予定、[iam-implementation-todo.md](../todo/iam-implementation-todo.md)）であり、実際にピン留めするHydraイメージのバージョンがこの機能を含むことを配線時に確認する必要がある
  - **顕在化・対応済み**: [cli-sdk-implementation-todo.md](../todo/cli-sdk-implementation-todo.md) Phase 6の配線時にこのリスクが実際に顕在化した。OSS版Ory Hydraはv2.0.0〜v2.3.0（OSS最終タグ）のいずれもDevice Authorization Grantを実装しておらず、Ory Network（Enterprise/SaaS）限定機能だったと判明。本ADRのUX判断自体は維持し、実装詳細を[ADR-0019](0019-iam-admin-bridges-device-flow-to-hydra.md)（IAM Admin自身がdevice grantサーバーを実装しHydraへブリッジする）に差し替えた **2026-12-15に訂正**: この確認はv2.3.0までである。Hydra v26.2.0は標準で対応しており、自前の中継をやめて標準に統一する方針は[ADR-0166](0166-device-authorization-is-unified-on-hydra-native-rfc-8628-and-mcp-uses-it.md)（proposed）。
- refresh tokenをCLI実行環境のディスクに永続化する必要があり（[cli-sdk-design.md](../design/cli-sdk-design.md) 4章）、これはWeb Consoleが[ADR-0015](0015-spa-token-storage-without-bff.md)で「メモリ内保持のみ・永続化しない」と決めた方針とは異なる。脅威モデルが異なる（ブラウザのXSSではなくローカルファイルシステムへのアクセス）ため意図的な差異だが、CLI側の資格情報ファイルのパーミッション・保管場所は別途明記する
