# ADR-0111: Functionの呼び出し認証は既定をIAM(Bearer＋`function.invoke`権限)とし、公開エンドポイントのper-router ForwardAuthで検証する

**Date**: 2026-10-12
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[ADR-0109](0109-function-model-immutable-versions-http-contract-and-limits.md) 4.は、呼び出し認証をv1のスコープ外とし、Functionの公開エンドポイントを`apps` entryPoint（ForwardAuthなし）で公開するとした（[ADR-0080](0080-tenant-default-hostname-and-wildcard-tls-on-dedicated-entrypoint.md)と同じ判断）。しかし関数は、Applicationより「他のワークロードや自動処理から呼ばれる小さな部品」として使われやすく、次の問題がある。

- 公開のままだと、未認証のリクエストがscale-to-zeroのFunctionを起こし、Quotaとコストを消費できる
- 同じProjectの別Applicationや別Functionだけが呼べる関数を作れない
- 認証は関数コードの責務とすると、利用者が毎回JWT検証を実装することになる。一方、プラットフォームには、Hydra JWTの検証（`pkg/tokenverify`）とRBAC（`pkg/authz`）が既にある

呼び出し経路は2種類ある。(1) 公開エンドポイント（Traefikの`apps` entryPoint経由）、(2) クラスタ内URL（ADR-0110の`function-invoker`とPubSubディスパッチャ）。(2)はTraefikを通らない。

プロダクトはリリース前で、後方互換は要件でない（AGENTS.md）。

## Decision

### 1. 認証モードはFunction単位で`IAM`と`PUBLIC`の2つ、既定は`IAM`

`Function.spec.invocation.auth: IAM | PUBLIC`（既定`IAM`）。コード・設定ではなくルーティングのポリシーなので、FunctionVersionには入れない（`schedules`と同じくFunctionに置く）。`UpdateFunction`で変更でき、変更は監査ログ（`function.updated`）に残す。`PUBLIC`は、利用者が明示的に選ぶ。

### 2. `IAM`モードの検証

公開エンドポイントのrouterにForwardAuth middlewareを付け、ワークロードクラスタ内の`function-auth`（小さなDeployment）に委譲する。

- `Authorization: Bearer <Minerva access token>`（Hydra JWT）を`pkg/tokenverify`で**ローカル検証**する（署名・有効期限・audience。JWKSはキャッシュ）。リクエストごとにIAMを呼ばない
- 続いて`pkg/authz`の`CheckPermission`で、**`function.invoke`**権限（Projectスコープ）を確認する。肯定結果は短時間（暫定30秒）、拒否はそれより短くキャッシュする。権限剥奪の反映遅延の上限はこのTTL
- 呼び出し元の例: 利用者、Project ServiceAccount、Workload Identity（[ADR-0067](0067-workload-identity-token-exchange-via-hydra-jwt-bearer-grant.md)）で交換したトークンを持つ同Projectの Application・Function。いずれも既存のRoleBindingで制御し、新しい資格情報の仕組みは作らない
- 認証成功後、`authResponseHeaders`で`X-Minerva-Principal-Id`を付与する。クライアントが送った同名ヘッダーは上書きする
- **`Authorization`ヘッダーはFunctionへ転送しない**。ForwardAuthの後段のheaders middlewareで空にする。Function本体は利用者のコードであり、呼び出し元のBearerトークン（audience `minerva-gateway`）を受け取ると、他のMinerva API（IAM Adminなど）へ再送できてしまうため（ADR-0050と同じ種類のリスク）。Functionが必要とするのは`X-Minerva-Principal-Id`のみ
- audienceは既存の`minerva-gateway`を使う。ユーザートークン・SAの`clientcredentials`・Workload Identity交換のトークンがそのまま通り、Function専用audienceの発行経路（Hydraのclient設定）を増やさない。上記のヘッダー除去を前提にする（専用audienceは、ユーザートークンの取得がCLI・Consoleで二重化するため見送り）
- middlewareの順序は、レート制限 → ボディ上限 → ForwardAuth。未認証のリクエストはactivatorより手前で拒否されるので、**scale-to-zeroのFunctionを起こさない**
- トークンなし・不正は401（`WWW-Authenticate: Bearer`）、権限なしは403
- **fail-closed**: `function-auth`が落ちている間は、Traefikがエラーを返してリクエストを通さない。複数replicaで冗長化する

`function.invoke`は`function`の権限キー一覧へ加え、`seed-iam-permissions`に同梱する。事前定義ロール（例: `function.invoker`）を新設する。

### 3. クラスタ内経路は認証しない（意図的な境界）。境界はEnvironmentで、CiliumのL7ポリシーが強制する

`function-invoker`とディスパッチャは、トークンなしでクラスタ内URLを呼ぶ。同じEnvironment内のPodからも到達できる。これは[ADR-0081](0081-tenant-runtime-pod-isolation-gvisor-pss-networkpolicy-quota.md)の「Environment内の通信は許可、Environment・Projectを跨ぐ通信は許可しない」と同じ信頼境界である。`IAM`モードが守るのは公開エンドポイントだけであることを、利用者向けドキュメントに明記する。

**境界の実装（2026-11-14追記、レビューCF-02 / DES-04）**: 内部経路は共有Traefikの`fninternal`を通り、ルートは`Host(<function-id>.<ns>.svc)`だけで選ばれる。認証がないので、他Environmentからの呼び出しを止めるのは呼び出し側Namespaceのegressだけである。KubernetesのNetworkPolicyは宛先のHostを区別できず、Traefik Podの9082番を許すと全EnvironmentのFunctionに届いたため（Kind・Ciliumで別Environmentの`IAM`モードのFunctionが無トークンで200を返すことを再現した）、各env Namespaceに`CiliumNetworkPolicy` `allow-egress-to-own-functions`を置き、Traefik Podの9082への通信を**HTTPのHostが自Namespace（`<id>.<ns>.svc`）のものに限る**。Hostヘッダを偽装する経路（自分のFunctionの名前に他Environmentの`Host`を付ける）も同じ規則で拒否される。正規の呼び出し元（スケジュール実行のJob、Pub/Subトリガーのディスパッチャ、同一Environmentの他のApplication・Function）はすべて同一Namespace内を呼ぶので影響を受けない。このポリシーが9082番のegressを許す唯一のものであること（L4だけの許可を足すとCiliumは和集合を取りHostの制限が外れる）、Knative有効なクラスタのCNIがCiliumであること（CRDが無いとEnvironmentはReadyにならない）が前提である。

### 4. v1に含めないもの

- 第三者のWebhook向けHMAC・APIキーの検証。ボディ依存でプロバイダごとに方式が違うため、関数コードの責務とする（機密値はConfig/Secretで渡す）
- Function単位の細粒度の権限。RBACの粒度（[ADR-0008](0008-custom-bitmask-rbac-over-opa.md)）に合わせ、Projectスコープとする

### 5. Traefikへの接続は`IngressRoute`の自前生成（スパイクS8・S9で確定）

TraefikのKnative providerはrouter単位でmiddlewareを付けられない（S8）。そのため`FunctionReconciler`が`IngressRoute`を直接生成してmiddlewareを参照させる。Knativeのネットワーク層（provider）自体を使わず`Configuration`を直接作る構成に確定している（[ADR-0108](0108-faas-runtime-knative-configuration-with-self-generated-ingressroute.md)）。

## Alternatives Considered

### Alternative 1: v1は公開のみ（ADR-0109 4.のまま）
- **Pros**: 実装が最小。ADR-0080と一貫する
- **Cons**: 未認証でscale-to-zeroを起こされる。Project内限定の関数が作れない。JWT検証が関数ごとの自前実装になる
- **Why not**: 既存のtokenverify/authzを使えば実装コストが小さく、安全側の既定を与えられる

### Alternative 2: ForwardAuthでリクエストごとにIAM Authzを呼ぶ
- **Pros**: 権限の即時反映。`function-auth`が単純
- **Cons**: 全呼び出しでIAM Authzへの往復が入り、マルチクラスタ（[ADR-0097](0097-multi-cluster-workload-clusters-for-execution-platform-scale.md)）ではPlatformクラスタを跨ぐ。IAM Authzが単一障害点に近づく（[ADR-0002](0002-traefik-as-edge-gateway.md)と同じ懸念）
- **Why not**: JWTはローカル検証し、権限確認のみ短TTLキャッシュにする

### Alternative 3: `apps` entryPoint全体にForwardAuthを掛け、`function-auth`がホストからモードを引く
- **Pros**: `IngressRoute`の自前生成に依存しない
- **Cons**: Applicationの公開トラフィックにも余計なホップが入る。Applicationは公開が既定（ADR-0080）で、方針が変わってしまう
- **Why not**: 影響範囲がFunction以外へ広がる

### Alternative 4: Pod内（サイドカー）で検証する
- **Pros**: クラスタ内経路も同じ検証で守れる
- **Cons**: Podごとに資源が増え、未認証のリクエストがFunctionを起こす（scale-to-zeroを守れない）
- **Why not**: 省リソース方針に反する

## Consequences

### Positive
- 既定でFunctionが保護され、未認証トラフィックでコールドスタートや課金が発生しない
- 既存のRoleBinding・Workload Identityで「Project内限定の関数」を表現できる
- 関数コードがJWT検証を持たなくてよい（`X-Minerva-Principal-Id`を信頼できる）

### Negative
- `function-auth`という常駐コンポーネントが増える
- 既定が`IAM`のため、hello-worldでもトークンの取得が必要になる（CLIに呼び出しの補助が要る）
- クラスタ内経路は保護されない（同一Environment内は無認証。Environmentを跨ぐ呼び出しはCiliumのL7ポリシーで拒否する）
- Knative有効なクラスタにCiliumが前提になり、env NamespaceごとにCiliumのEnvoy（L7）を通る

### Risks
- `Authorization`の除去を忘れると、Function作成者が呼び出し元のトークンを奪える。e2eで「Function本体が受け取るリクエストに`Authorization`が無い」ことを必ず検証する
- ForwardAuth込みの追加遅延（S8 (d)）は`function-auth`の実装後（Phase 3）に実測し、閾値を超えたらキャッシュ方針を見直す
- マルチクラスタで、`CheckPermission`がワークロードクラスタからPlatformへ出る遅延とキャッシュ命中率
- 権限剥奪の反映がキャッシュTTLだけ遅れる

## Related

- [ADR-0109](0109-function-model-immutable-versions-http-contract-and-limits.md)（4.を本ADRで置き換える）・[ADR-0080](0080-tenant-default-hostname-and-wildcard-tls-on-dedicated-entrypoint.md)・[ADR-0110](0110-function-triggers-http-and-schedule-first-pubsub-via-dispatcher.md)・[ADR-0067](0067-workload-identity-token-exchange-via-hydra-jwt-bearer-grant.md)・[ADR-0006](0006-hydra-jwt-access-token-strategy.md)
- [function-design.md](../design/function-design.md)・[function-spike-plan.md](../spikes/function-spike-plan.md)
