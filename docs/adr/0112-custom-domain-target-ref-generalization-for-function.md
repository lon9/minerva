# ADR-0112: カスタムドメインの参照先を`targetRef`（Application | Function）に一般化し、Functionの公開経路は`status.route`のmiddleware付きで渡す

**Date**: 2026-10-16
**Status**: accepted
**Deciders**: lon9, Claude

## Context

カスタムドメイン（[ADR-0103](0103-routing-service-claims-in-postgres-realization-via-customdomain-crd.md)〜[ADR-0105](0105-custom-domain-tls-per-domain-cert-manager-http01.md)）の参照先はApplication（`kind=web`）だけで、FaaSのFunctionは既定ホスト名のみ（[ADR-0108](0108-faas-runtime-knative-configuration-with-self-generated-ingressroute.md)、[function-design.md](../design/function-design.md)はv1スコープ外）。Routing Serviceの設計は`applicationRef`から`targetRef`への一般化の余地を残してあった（[routing-service-design.md](../design/routing-service-design.md) 1.）。

Functionの公開経路はApplicationと違い、バックエンド以外に**経路を成り立たせる部品**がある。

- `IngressRoute`は`<fn>-ratelimit`・`<fn>-bodylimit`・（IAMモードなら）`<fn>-auth`・`<fn>-headers`のmiddlewareをこの順に束ねる。`<fn>-auth`はForwardAuthで、`function.invoke`の検証が呼び出し認証の全てである（[ADR-0111](0111-function-invocation-auth-iam-default-via-forwardauth.md)）。カスタムドメインの`IngressRoute`がこれを付けずにバックエンドへ直結すると、**IAMモードの認証が素通りになる**
- `<fn>-headers`はactivatorへRevisionを伝える（`Knative-Serving-Revision`）。これが無いとKnativeのactivatorは宛先を解決できない
- バックエンドは`FunctionVersion`切替のたびに`<function-id>-<version-id>`のServiceへ変わる
- `function-auth`のForwardAuthは`/projects/<project_id>`のパスだけで判断し、Hostを見ない（`services/function/auth/handler.go`）。カスタムホスト名でも同じ検証が使える

今のrouting-controllerは`Application.status.route`（`{kind,name,port}`）だけを読み、middlewareを知らない。また`route`が`nil`になったとき既存の`IngressRoute`を消さない（Applicationでは`nil`は「未公開」か「worker」で、公開済みの経路が消える状況が無かった）。Functionは`unpublish`（認証フックが未設定のときのfail closed、`HostnameConflict`）で公開済みの経路を取り下げるため、この前提が成り立たない。

## Decision

### 1. 参照先は`targetRef {kind, name}`にする（kind = `Application` | `Function`）

pre-releaseなので互換は持たず、直接置き換える。

- `CustomDomain` CRD: `spec.applicationRef`を`spec.targetRef`（`kind`はenum、`name`はMinLength=1）に置き換える。`ownerReference`は参照先のオブジェクト（Application または Function）にする（ADR-0103の4.と同じ理由でGC連鎖させる）
- Postgres `custom_domains`: `application_id`を`target_kind`・`target_id`に置き換える（マイグレーションは直接編集）。一意性は従来通りホスト名の部分一意インデックスで、参照先の種類に依存しない。上限（Project 20、参照先あたり10）は参照先ごとに数える
- API（`paas.routing.v1`）: 参照先は`oneof target { string application_id; string function_id; }`にする。kindとidの汎用ペアにしないのは、IDの書式検証（`workloadid`）とMCPのフィールド説明を型ごとに保つため。`CustomDomain`メッセージにも同じ`oneof`を返す。`ListCustomDomains`のフィルタは`application_id`・`function_id`の任意フィルタ2つにする
- `ApplicationDirectory`は`TargetDirectory`にし、`kind=web`のApplicationの検証にFunctionの検証を足す。Functionは「同じProjectのEnvironmentにある」「`status.hostname`が空でない（CNAME先が決まっている）」を満たすこと

### 2. 経路の受け渡しは共通型`WorkloadRoute`にし、middlewareの並びを含める

`ApplicationRoute`を`WorkloadRoute`に改名し、フィールド`middlewares []string`（同じNamespaceのTraefik Middleware名、適用順）を足す。`Application.status.route`は従来通り`middlewares`なしで出し、`Function.status.route`を新設する。

- OrchestratorのFunctionReconcilerは、公開経路を組み立てるのと同じ箇所で`status.route`を書く: backend=`{Service, <function-id>-<version-id>, 80}`、`middlewares`は公開`IngressRoute`と**同じ順序・同じ集合**（rate→body→（IAMなら）auth→headers）。経路の組み立てと`status.route`が食い違わないよう、同じ関数から両方を導く
- 公開しない状態（`unpublish`と同じ条件、`currentVersionRef`未確定、`HostnameConflict`）では`status.route`を`nil`にする
- `status.route`は、middlewareと公開`IngressRoute`の更新が済んでから書く。切替時に、バックエンドだけ先に新Revisionへ向く時間が無いようにする
- routing-controllerはmiddlewareを解釈しない。`IngressRoute`の`routes[0].middlewares`にそのまま列挙する。認証・レート・本文上限の知識はOrchestrator側に閉じる

### 3. routing-controllerは`route`が`nil`のとき、既存の`IngressRoute`を取り下げる

`status.route`が`nil`になった（Functionがfail closedで取り下げた）場合、`CustomDomain`の`IngressRoute`を削除し、`RouteReady=False`（`reason: TargetNotReady`、旧`ApplicationNotReady`を改名）にする。証明書（`Certificate`・Secret）は残す。Applicationにも同じ規則を適用する（公開済みの経路が消える状況が無いので、挙動は変わらない）。これにより「IAMの認証フックが無いのにカスタムドメイン経由では素通り」を防ぐ。

### 4. watch・DNS・TLSは参照先の種類に依存させない

- routing-controllerは`Application`に加えて`Function`をwatchし、`spec.targetRef`が一致する`CustomDomain`を再キューする
- DNS検証のCNAME先は、参照先の`status.hostname`（Applicationは従来通り、Functionは`Function.status.hostname`）にする（[ADR-0104](0104-custom-domain-ownership-by-txt-token-and-routing-target-dns-check.md)）
- TLSはADR-0105のまま（ドメインごとの`Certificate`、HTTP-01）。HTTP-01のsolverのIngressはより長いルールで勝つ想定のため、IAMモードのFunctionでも`/.well-known/acme-challenge/`がForwardAuthに止められないはず。実機で確認する（envtestでは検証できない）

### 5. 認可・クォータ・監査

- 権限は既存の`routing.domain.*`を使う。Functionに対する追加確認は、参照先のFunctionがProjectに属することだけ
- `Function`が`Ready`でなくても作成は許し、`RouteReady`で状態を返す（Applicationと同じ扱い）
- 監査・通知のイベントは参照先をペイロードに含めていない（ホスト名のみ）ので変更しない

## Alternatives Considered

### Alternative 1: Function専用の別CRD（`FunctionDomain`）と別claimテーブルを作る
- **Pros**: 既存のCustomDomainに触れずに足せる
- **Cons**: 一意性の強制（ホスト名は全参照先で一意でなければならない）が二つのテーブルに割れる。証明書・DNS検証・状態遷移・UIがすべて二重になる
- **Why not**: 参照先が違うだけで、claimのライフサイクルは同一

### Alternative 2: Function自身の`IngressRoute`に`Host(<custom>)`を追加する（OrchestratorがCustomDomainを読む）
- **Pros**: middlewareの共有が自然で、routing-controllerがFunctionを知らなくてよい
- **Cons**: `IngressRoute.tls.secretName`は1つで、既定ホスト名のワイルドカードとドメインごとの証明書が同居できない。Orchestratorがルーティングの請求を読むことになり、ADR-0103の責務分離（証明書の知識をOrchestratorに持たせない）に反する
- **Why not**: TLSの割り当てが成立しない

### Alternative 3: middleware名を命名規則（`<fn>-auth`など）でrouting-controllerに埋め込む
- **Pros**: `status.route`のスキーマ変更が要らない
- **Cons**: 認証の有無（IAM/public）をrouting-controllerが再判定することになり、Orchestratorと判定が割れると認証が素通りする。規則の変更のたびに両方を直す
- **Why not**: fail closedの判断は一箇所（Orchestrator）に持つべき

### Alternative 4: 参照先を汎用の`target_kind`＋`target_id`のペアとしてAPIにも出す
- **Pros**: 種類が増えたとき（Worker/Job等）にprotoを変えなくてよい
- **Cons**: IDの書式検証・MCPのフィールド説明・エラー文が型ごとに分けにくい
- **Why not**: 種類が実際に増える場面で`oneof`にフィールドを足すだけで済み、先回りの汎用化に見合わない（YAGNI）

## Consequences

### Positive
- FaaSの関数に独自ドメインを付けられる。claim・DNS検証・証明書・状態遷移・UIは既存のものを共有する
- 認証・レート制限・本文上限が、カスタムドメイン経由でも既定ホスト名と同じ集合で適用される。判断はOrchestratorの一箇所
- 参照先の種類が増えても、`status.route`を公開できれば足せる

### Negative
- `ApplicationRoute`の改名（`WorkloadRoute`）、`CustomDomain` CRD・`custom_domains`テーブル・protoの破壊的変更が、CLI・SDK・MCP・Console・docsに及ぶ
- カスタムドメインの`IngressRoute`はFunction側のmiddlewareに依存する。Orchestratorがmiddlewareの名前や構成を変えるとき、`status.route`を同時に更新する必要がある

### Risks
- バージョン切替・ロールバックで古いRevisionを削除する際、カスタムドメインの`IngressRoute`が削除済みのServiceを短時間指す。公開`IngressRoute`の更新後に`status.route`を書く順序と、routing-controllerのFunction watchで窓を縮める。切替直後の欠落は実機で測る（2026-10-16実測: kind開発クラスタで切替中に200msごとにカスタムホスト名へGETし、57リクエスト中失敗0）
- カスタムドメインとFunction既定ホスト名でレート制限のカウンタが共有される（同じMiddlewareオブジェクトのため）。意図した挙動だが、両経由の呼び出しを合算して制限される
- 実機でしか確認できない点: IAMモードでの`acme-challenge`、`status.route`の`nil`化に伴う`IngressRoute`削除、切替時の欠落

## Related

- [ADR-0064](0064-faas-as-separate-function-crd-caas-first.md)
- [ADR-0103](0103-routing-service-claims-in-postgres-realization-via-customdomain-crd.md)
- [ADR-0104](0104-custom-domain-ownership-by-txt-token-and-routing-target-dns-check.md)
- [ADR-0105](0105-custom-domain-tls-per-domain-cert-manager-http01.md)
- [ADR-0108](0108-faas-runtime-knative-configuration-with-self-generated-ingressroute.md)
- [ADR-0111](0111-function-invocation-auth-iam-default-via-forwardauth.md)
- [routing-service-design.md](../design/routing-service-design.md)
- [function-design.md](../design/function-design.md)
