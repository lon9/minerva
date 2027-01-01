# ADR-0145: クラウド検証環境のTLS終端はノードのCaddy(HTTP-01)、クラスタ間の信頼は私設CAをファイルで配る

**Date**: 2026-11-25
**Status**: accepted
**Deciders**: lon9

> 検証環境の計画は `docs/design/multicluster-cloud-test-plan.md`、実装は `deploy/infra/vultr/`。

## Context

OCIの検証環境にはロードバランサがない。一方で `deploy/helm/traefik` のweb entryPointは平文HTTPで、前段でのTLS終端を要求する。

クラスタをまたぐ接続には私設CAが2種類ある。1つはworkload entryPoint(8002)のサーバー証明書のCA(cert-manager)で、もう1つは各ワークロードのkube-apiserverのCA(k3s)である。調べたところ、CAの信頼より手前に次の問題があった。

- workload entryPointは本番チャートではTLSだが、ワークロード側のgRPCクライアントはすべて平文だった。KindのスタックはここのTLSを無効にしているので、表に出ていなかった。
- iam-adminはワークロードのJWKSを、OSの信頼ストアだけで取得していた。

## Decision

1. **Platformのweb entryPointのTLSは、ノード上のCaddyで終端し、証明書はACME HTTP-01(とTLS-ALPN-01)で取る。** 2026-11-23の決定はDNS-01だった。Platformの名前は固定で80番も開けるので、HTTP-01に変えた。
2. **ワークロード側のcontrollerは、`<SERVICE>_PLATFORM_CA_FILE` を指定するとTLSで接続し、そのCAをシステムの信頼ストアに加える**(`pkg/platformtls`)。対象はgRPC、トークン取得、ログのS3、JWKSである。指定しなければ、これまでどおりクラスタ内の平文になる。サーバー証明書はcert-managerの私設CAのままにする。
3. **iam-adminは `IAM_ADMIN_CLUSTER_CA_FILE` のCAを足して、ワークロードのJWKSを取得する。** 中身は各ワークロードのapiserverのCAをまとめたファイルである。
4. **テナントNATSのサーバー証明書は公開CAから、cert-managerのDNS-01で取る(2026-11-26)。** テナントのアプリケーションが設定なしで信頼できる。PlatformのCoreDNSは `nats.<domain>` をクラスタ内のNATSのServiceに向ける。pubsub-adminとfunction-trigger-dispatcherは公開名で証明書を検証し、INFO-firstのまま接続する。Traefikを通るテナントはTLS-firstで接続する。
5. **HydraはPublic APIの `/oauth2/`、`/.well-known/`、`/userinfo` だけを、`hydra.<domain>` でTraefikに出す(2026-11-26)。** 管理APIは出さない。
6. CAはConfigMapで配る。ワークロード側の `platform-ca` とPlatform側の `cluster-ca` は `wire.sh` が作る。
7. **DatabaseのバックアップだけはPublicなS3の名前(443、公開証明書)を使う。** Barman Cloudプラグインには、この方法で私設CAを渡せないためである。

## Alternatives Considered

### Alternative 1: CaddyをDNS-01のままにする
- **Pros**: 80番が使えなくても証明書が取れる。
- **Cons**: Cloudflareのモジュールを入れたCaddyが要り、DNS編集トークンを公開ノードに置く。
- **Why not**: Caddyの証明書にDNS-01が必要になる理由がない。PlatformはNATSの証明書(Decision 4)のためにDNS編集トークンをSecretに持つが、Caddyには渡さない。

### Alternative 2: 8002のサーバー証明書を公開CAにする
- **Pros**: クライアントへCAを配らなくてよい。
- **Cons**: 8002の証明書の名前もDNS-01で管理することになる(トークン自体はDecision 4でPlatformにある)。iam-nodeagentとOTLPの `ca.crt` の扱いも変わる。gRPCのTLS対応は、この案でも必要になる。
- **Why not**: mTLSのクライアントCAと配布の手順は残るので、減る作業が少ない。

### Alternative 3: `SSL_CERT_FILE` でプロセスの信頼ストアを差し替える
- **Pros**: HTTPの信頼はコードを変えずに足せる。
- **Cons**: システムのCAと私設CAを連結したファイルを作って保つ必要がある。プロセス全体の信頼が変わる。gRPCを平文からTLSにする変更は別に要る。
- **Why not**: TLSに切り替える設定がどのみち要るので、同じ設定でCAも指定する。

### Alternative 4: クラスタ登録に `ca_pem` を持たせる
- **Pros**: クラスタごとに信頼する相手を限れる。
- **Cons**: proto、DB、Consoleの変更が要る。
- **Why not**: 今の規模では変更が大きい。必要になれば移る。

## Consequences

### Positive
- 追加のクラウドリソースなしで、実ドメインのTLSが通る。
- クラスタ内の通信は変わらない。

### Negative
- `IAM_ADMIN_CLUSTER_CA_FILE` のCAは、どのクラスタのJWKSの取得にも使われる(クラスタごとには分かれない)。
- CAのファイルは起動時に1回だけ読む。CAを入れ替えたら再起動が要る。
- PlatformのクラスタもCloudflareのDNS編集トークンをSecretに持つ。権限は1つのゾーンのDNS編集に限り、検証後に失効させる。

2026-11-26に、ワークロードのorchestratorの監査記録(8002の `AuditIngestService` と監査クライアントのCA設定)と、GoのSDKとCLIのTLS(`https://` のエンドポイント)を実装した。それまでの制限は解消した。

### Risks
- Caddyを通すと、web entryPointのレート制限は、利用者ではなく接続元(Caddy側)のアドレスを数える。2026-11-26にKindで再現し、`webClientIPDepth: 1`(Caddyが付ける `X-Forwarded-For` の右端で数える。対象はweb entryPointの送信元IP単位の5つ)で直した。これは、TraefikがCaddyの接続元を `forwardedHeaders.trustedIPs` で信頼している場合だけ効く。信頼していないと、ヘッダーが落ちて全員が1つの枠に戻る。k3sとCiliumで見える接続元は実機で確認する。信頼する範囲はPodのCIDRを含むので、PlatformのPodはweb entryPointに `X-Forwarded-For` を偽装できる(PlatformにテナントのPodは無い)。テナントも動かすPlatformでは、テナントのPodが同じことをできる(2026-12-01にKindで再現)。その構成では、テナントのPodが接続元にできるアドレスを `trustedIPs` に入れない。検査する仕組みは無く、RUNBOOKに書くだけにする(2026-12-01に利用者が選択)。
- k3sは既定で匿名認証を無効にする。cloud-initは `anonymous-auth=true` を指定し、匿名で読めるのはRBACで許した範囲だけになる。6443はNSGで相手と管理者に限る。
