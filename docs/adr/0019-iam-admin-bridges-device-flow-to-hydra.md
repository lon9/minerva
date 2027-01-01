# ADR-0019: IAM AdminがOAuth2 Device Authorization Grantを自前実装し、Hydraへの認可コードフローとしてブリッジする

**Date**: 2026-09-05
**Status**: superseded by [ADR-0166](0166-device-authorization-is-unified-on-hydra-native-rfc-8628-and-mcp-uses-it.md)（自前のサーバーは2026-12-16に削除した）
**Deciders**: lon9, Claude

## Context

[ADR-0018](0018-cli-device-authorization-grant.md)はCLIのUser認証にOAuth2 Device Authorization Grant（RFC 8628）を採用し、Hydraのdevice authorization endpoint/token endpointをCLIが直接叩く設計とした。同ADRの「Risks」節は「Ory HydraのDevice Authorization Grant対応バージョン（v2.2以降）を前提とする」「実際にピン留めするHydraイメージのバージョンがこの機能を含むことを配線時に確認する必要がある」と明記しており、これはまさにその配線時（[cli-sdk-implementation-todo.md](../todo/cli-sdk-implementation-todo.md) Phase 6のE2Eテスト実装時）に検証すべき項目だった。

Phase 6のE2Eテスト実装にあたり検証した結果、**OSS版Ory HydraはRFC 8628 Device Authorization Grantを一度も実装していない**ことが判明した。OSS版としてタグ付けされた最終リリースであるv2.3.0を含め、v2.0.0〜v2.3.0のどのバージョンの設定スキーマ（`spec/config.json`）にも`urls.device.*`やdevice authorization関連の設定項目は存在しない。Device Authorization Grantに関するHydraの機能（`urls.device.verification`等）はOry Network（Ory Enterprise / SaaS）限定の機能として提供されており、本プロジェクトが前提とするセルフホスト・OSS配布（[ADR-0016](0016-oss-public-cloud-positioning-web-console.md)）の運用形態では利用できない。

この結果、Phase 2で実装済みのCLI/SDK側device flowコード（`sdk/go/auth.StartDeviceLogin`/`WaitForDeviceLogin`、`hydralogin.HydraClient.RegisterDeviceFlowClient`）は、実際のHydraに対しては一度も疎通確認されておらず、かつ原理的に疎通できない状態のまま実装されていた。ADR-0018が定めたUXそのもの（ブラウザレスホストでのCLIログイン）は引き続き必要であり、この前提の欠落だけを理由にADR-0018のUX判断（Alternative 2の再検討やAlternative 1への差し戻し）まで覆す必要はないと判断した。

## Decision

**IAM Admin自身がRFC 8628のDevice Authorization Grantサーバーを実装し**、内部的にはHydraの既存のAuthorization Code + PKCEフロー（[ADR-0015](0015-spa-token-storage-without-bff.md)でWeb Console向けに実績のある方式）にブリッジする。CLIからは引き続き標準的なRFC 8628のdevice flowクライアントとして振る舞う（`golang.org/x/oauth2`の`Config.DeviceAuth`/`Config.DeviceAccessToken`はエンドポイントの実装がHydra自身かIAM Adminかを区別しないため、[cli-sdk-design.md](../design/cli-sdk-design.md)/`sdk/go/auth`のクライアント側コードは変更不要）。

具体的なエンドポイント構成（IAM Adminが新たにホストするHTTPサーフェス）:

1. `POST /iam/device/authorize`（RFC 8628 §3.1 device authorization request/response）: `device_code`（不透明な相関キー）と`user_code`（人間が手入力できる短いコード、`XXXX-XXXX`形式）を発行し、Redis（`db/cache`、TTL=`expires_in`）にpendingとして保存する。`verification_uri`/`verification_uri_complete`はIAM Admin自身の`/iam/device`を指す
2. `GET/POST /iam/device`: `user_code`を人手で入力させるフォーム（ADR-0018が想定するブラウザレスホストでの「別デバイスで開いてコードを入力する」体験をそのまま提供）。有効な`user_code`が提出されたら、IAM Admin自身をpublicなOAuth2クライアント（PKCE、client_secretなし）としてHydraの`/oauth2/auth`にリダイレクトする。これは通常のUserログインと同じ`login_challenge`/`consent_challenge`フロー（既存の`hydralogin.LoginHandler`/`CallbackHandler`/`ConsentHandler`、Googleログイン込み）にそのまま合流するため、**それらの既存コードは一切変更しない**
3. `GET /iam/device/callback`: Hydraからの認可コードコールバックを受け、IAM AdminがPKCE code_verifierを使ってHydraの`/oauth2/token`と直接（サーバー間で）コード交換する。得られたaccess_token/refresh_tokenをRedis上のdevice_codeレコードに`approved`として保存する
4. `POST /iam/device/token`: RFC 8628 §3.4のポーリングエンドポイント。`authorization_pending`/`access_denied`/`expired_token`のエラーセマンティクスを実装し、承認済みなら保存済みトークンを一度だけ返す（リプレイ防止のため返却後にレコードを削除）。`slow_down`は意図的に実装しない — `golang.org/x/oauth2`のクライアント（`AuthStyleAutoDetect`）は失敗したポーリングのたびに、クライアント認証方式を変えた2回目のリクエストを同一tick内で自動的に再試行するため、素朴な「前回ポーリングからの経過時間」チェックではこの無害な再試行そのものを過剰ポーリングと誤検知してしまう。`slow_down`はRFC上もクライアントへの任意のガイダンスであり実装必須ではないため、常に`authorization_pending`を返す方が単純かつ安全

CLIのdevice flow用クライアント登録は、Hydra上では「device_codeグラント」ではなく**通常のpublicなauthorization_code + refresh_tokenクライアント**（`hydralogin.HydraClient.RegisterDeviceBridgeClient`、redirect_uriはIAM Admin自身の`/iam/device/callback`のみ）として登録し直す。旧`RegisterDeviceFlowClient`（存在しないHydraのdevice_codeグラントを指定していた）は削除する。

## Alternatives Considered

### Alternative 1: ADR-0018を撤回し、Authorization Code + PKCE + ローカルloopbackサーバーに変更する
- **Pros**: 実装がWeb Consoleとほぼ同じで済み、最も単純
- **Cons**: ADR-0018が明示的に却下した理由（SSH接続先・コンテナ内などブラウザレスホストでの利用）がそのまま失われる。これは後付けの妥協ではなく、当初から明記された要求である
- **Why not**: Hydraの制約は「HydraにOAuth2の低レベル実装を求める」という実装詳細の欠落であって、「ブラウザレスホストでのUser認証」という要求そのものが不要になったわけではない。要求を満たしたまま実装詳細を変える方を優先する

### Alternative 2: Hydra自体をOry Network（Enterprise/SaaS）に切り替える
- **Pros**: Hydra本体がRFC 8628を提供するため、ADR-0018の実装をそのまま活かせる
- **Cons**: [ADR-0016](0016-oss-public-cloud-positioning-web-console.md)が明示的に選んだ「OSS配布・セルフホスト」という位置付けと正面から矛盾する。利用者にOry Networkの契約・課金を強制することになる
- **Why not**: プロジェクトの根幹方針（ADR-0016）と衝突するため、機能一つのために採用できない

### Alternative 3: User向けCLIログインを諦め、ServiceAccount（Client Credentials）のみをサポートする
- **Pros**: 実装が最も単純（ADR-0018のAlternative 2と同じ）
- **Cons**: ADR-0018時点で既に却下済みの理由がそのまま当てはまる
- **Why not**: ADR-0018のAlternative 2で却下済みの理由を覆す新情報がない（Hydraの実装詳細の欠落は、この却下理由とは無関係）

## Consequences

### Positive
- ADR-0018が定めたUX（ブラウザレスホストでの一貫したログイン体験）を実装詳細だけ差し替えて維持できる
- Web Consoleの既存login/consent/Googleログインコード（`hydralogin.LoginHandler`/`CallbackHandler`/`ConsentHandler`）を一切変更せずに再利用できるため、認可コードフロー自体の正しさは既にADR-0015配下でE2E検証済みのものに乗る
- CLIのSDK側コード（`sdk/go/auth.StartDeviceLogin`/`WaitForDeviceLogin`）はエンドポイントの向き先（HydraからIAM Adminへ）を変えるだけで、RFC 8628クライアントとしてのロジックは無変更で済む

### Negative
- IAM Adminが新たにOAuth2 Authorization Serverの一部（device_code発行・ポーリング・状態管理）を自前実装することになり、Hydraに任せきりにできない分の実装・保守コストが増える
- device_code/user_codeの一時状態をRedisで管理する新しい責務がIAM Adminに追加される（TTL管理・リプレイ防止の実装が必要）

### Risks
- IAM Admin自身がHydraに対して認可コードを交換する「confidential」ではなく「public + PKCE」なクライアントとして振る舞うため、client_secretの管理は不要になるが、`/iam/device/callback`のredirect_uriがHydra上に正しく固定登録されていることに認可コードの奪取耐性が依存する（Web ConsoleのPKCE運用と同じ脅威モデル、[ADR-0015](0015-spa-token-storage-without-bff.md)を参照）

## Addendum (2026-11-14): 確認画面とブラウザ束縛

レビュー（CF-08）で、攻撃者が取得した`user_code`を被害者のブラウザに送らせると、被害者のセッションで承認が完了し`device_code`を持つ攻撃者がトークンを受け取れることが分かった（RFC 8628 §5.4）。上のDecisionを次のとおり補う。決定本文は変更しない。

- 状態に`AwaitingConfirmation`を追加する。`GET /iam/device/callback`はコード交換までを行い、トークンを保持したままこの状態にとどめ、確認画面（サインイン中のアカウント、要求元IPと時刻、`user_code`、許可/拒否）を返す。`POST /iam/device/token`はこの状態の間`authorization_pending`を返す。上の3の「`approved`として保存する」は、確認画面で「許可」が押された時点に読み替える。
- 新規`POST /iam/device/confirm`は、(a) 確認画面の隠しフィールドのトークン、(b) `user_code`を送信したブラウザに`POST /iam/device`で発行した`SameSite=Strict`のcookie、の両方のハッシュが一致するときだけ承認する。どちらかが欠けるか不一致なら一律403で状態は変わらない。「拒否」は`Denied`にして保持トークンを破棄する。
- `GET /iam/device`は`SameSite=Strict`のCSRF cookieと同値の隠しフィールドを発行し、`POST /iam/device`は一致する組だけを受ける。クロスサイトのフォーム送信はcookieが付かず403になる。callbackはIdP/Hydraからのリダイレクトで届きStrict cookieが付かないため、cookieはcallbackでは要求せず確認POSTで初めて照合する。
- callbackの`state`は1回の交換にだけ使える。`Pending`以外のレコードへのcallbackは400で、状態を変えない。
- 要求元IPはTraefikが付与した`X-Forwarded-For`の最後の要素（無ければTCPピア）で、表示専用である。
- 確認前後に保持するaccess/refresh/IDトークンは、Valkeyへ書く前に`pkg/secretbox`（AES-GCM、`device_code`をAADに束縛）で封印する。`cache.DeviceAuthorizationCache`は鍵束を必須とし、鍵が無い状態でトークンを持つレコードを保存しようとすると失敗する（平文では保存しない）。
- Traefikの`iam-login-flow`ルータにクライアントIP単位の`rateLimit`（`minerva-login-ratelimit`、average 5/s、burst 20）を付ける。トークンが存在する前から到達できる経路のため、`user_code`の推測とHydra/IdPへの負荷に対する唯一の歯止めである。

## Addendum (2026-12-15): 前提はHydra v26.2.0では成り立たない

Contextの「OSS版HydraはRFC 8628を実装していない」は、v2.3.0までの確認である。v26.2.0は標準で対応している（discoveryに`device_authorization_endpoint`、`POST /oauth2/device/auth`が200）。自前の中継をHydra標準に置き換える方針は[ADR-0166](0166-device-authorization-is-unified-on-hydra-native-rfc-8628-and-mcp-uses-it.md)（proposed）。置き換えが済むまで、この決定は有効である。
