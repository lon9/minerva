# ADR-0059: EnvironmentのK8s Namespace払い出しは新設するEnvironment CRDをApplication Serviceが作成しOrchestratorがreconcileする方式で行う

**Date**: 2026-09-28
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[control-plane-architecture.md](../architecture/control-plane-architecture.md) 8章のフェーズ分割で残っているApplication/Build/Release/Orchestratorサービス群の設計に着手するにあたり、最初に解決が必要な依存関係がある。[project-service-design.md](../design/project-service-design.md) は「Namespace = Project/Environment」という命名規則（`{project_id}-{environment_name}`）を前提としつつ、「Namespace払い出し自体はOrchestrator Serviceの責務であり、Project Service自身はEnvironmentのメタデータ（名前・作成日時）をPostgresで管理するのみでK8sには一切触れない」と明記している。

つまりEnvironmentは現状「Postgresの行としては存在するが、対応するK8s Namespaceがいつ・誰の操作で作られるかは未定義」という状態にある。Application/Build/Release CRDはいずれもNamespace-scopedであるため、この決定なしには最初のCRD書き込み自体が成立しない。

[ADR-0003](0003-crd-based-state-management.md) は「CRDを正とする」という状態管理方針を既に決定しており、Namespace自体の生成もこの方針の対象に含めるのが一貫している。

## Decision

1. **cluster-scopedな`Environment` CRD（`environments.paas.dev/v1beta1`）を新設する**。`spec`は`projectID`・`environmentID`の2フィールドのみを持ち、`metadata.name`はNamespace名と同じ値（`env-{environment_id}`）とする。Environment名はProject Serviceで文字種・長さの制約がないTEXTで、大文字小文字を区別して一意なため、`{project_id}-{environment_name}`をDNS-1123に正規化するとNamespace名の63文字制限を超えたり、別Environmentが衝突したり、同名の再作成でTerminating中の旧Namespaceと衝突したりする。不変かつ一意な`environment_id`を使い、Environment名はCRDにもNamespaceにも持たせない（当初はannotation`paas.dev/environment-name`に持たせていたが、表示専用で誰も読まず、Environmentの改名に追従しないため2026-10-31に廃止した。名前の正本はProject Service。詳細は[application-execution-design.md](../design/application-execution-design.md) 3.0節）
2. **`Environment` CRDの作成はApplication Serviceが担当する**。Application ServiceのCreate/UpdateApplication RPCハンドラは、まずProject ServiceにgRPCで`environment_id`の実在と所属`project_id`を確認し（公開RPCにIDで1件引くものがないため、テナント向け`EnvironmentService.GetEnvironment(project_id, environment_id)`を新設する。Application Serviceのプリンシパルには、[ADR-0055](0055-notification-fanout-role-binding-instead-of-platform-admin-bypass.md)と同じ自己申告RoleBindingパターンで`project.environment.read`のみを持つ事前定義ロールをProject作成時に付与する。信頼済みシステムサービス限定のバイパスRPCは、テナント境界を曖昧にするため採らない。2026-09-29改訂、実装前のためADRを新設せず本Decisionを直接更新）、その後`Environment` CRDをidempotentにensureしてからApplication CRDを書き込む
3. **Orchestratorに`EnvironmentReconciler`を追加し、`Environment` CRDをwatchして実Namespace・ResourceQuota・NetworkPolicyを生成する**。Application ServiceはNamespaceの実在を待たずCRD書き込みを試行してよく、Namespace未作成で書き込めない場合は`UNAVAILABLE`とEnvironment CRDの`NamespaceReady` conditionを返し、呼び出し側の再試行で解消する（Application ServiceがOrchestratorの完了を同期的に待つ設計にはしない）

## Alternatives Considered

### Alternative 1: Project ServiceがEnvironment作成時に直接Namespaceを作成する
- **Pros**: 経路が単純（Environment作成→即Namespace作成の1ステップ）。新しいCRDを増やさずに済む
- **Cons**: Project Serviceに「K8sに一切触れない」という既存の明記された不変条件を破る変更が必要になる。Project ServiceはPostgres CRUDサービスとして設計されており、K8sクライアント・RBAC・kubeconfig管理を新たに持ち込むことになる
- **Why not**: 既存設計文書が明示的に「Namespace払い出しはOrchestratorの責務」としている前提を覆す理由がない。Project Serviceの責務をシンプルに保つ（KISS）

### Alternative 2: Application ServiceがEnvironment CRDを介さず直接Namespaceを作成する
- **Pros**: 中間CRDを1つ減らせる。Application Serviceがそのまま同期的にNamespace作成を試み、失敗時はエラーを返せる
- **Cons**: NamespaceのライフサイクルがCRDベースの状態管理（ADR-0003）の外に置かれ、ResourceQuota/NetworkPolicyの生成ロジックがApplication Service（K8s Custom Resourceへの薄い書き込みのみを想定していたプロセス）に混入する。OrchestratorがNamespace生成の完了状態を把握できず、reconcile loopで再検証する手段もなくなる
- **Why not**: ADR-0003の一貫性（Namespaceを含むK8sへの反映は全てOrchestratorのreconcileを経由させる）を優先する。Application Serviceを「CRDへの薄い翻訳層」に留める設計方針（[application-execution-design.md](../design/application-execution-design.md) 参照）とも整合する

### Alternative 3: Orchestrator自身がProject ServiceのEnvironment一覧をポーリングしてNamespaceを同期する
- **Pros**: Application Serviceに新たな責務（Environment CRDのensure）を持たせずに済む
- **Cons**: OrchestratorがProject Serviceの内部データモデル（Postgresの`environments`テーブル）に直接依存することになり、サービス境界を跨いだポーリングという新しい非同期パターンを持ち込む。既存サービス間連携（gRPC同期呼び出し、またはCRD watch）のいずれの型にも当てはまらない
- **Why not**: ポーリングは変更検知の遅延・Project Service側の負荷双方で既存パターンより劣る。CRD watchの方がK8sネイティブで一貫している

## Consequences

### Positive
- NamespaceのライフサイクルもCRDベースの状態管理（ADR-0003）に統一され、Orchestratorの`EnvironmentReconciler`が単一の反映経路になる
- Project Serviceの「K8sに触れない」という既存の設計上の不変条件を維持できる
- Application ServiceがEnvironment CRDのensureを行うタイミングは「最初のApplication作成時」で自然に決まり、Environment作成直後にNamespaceを即座に用意する必要がない（未使用のEnvironmentに対してNamespaceを無駄に持たずに済む）

### Negative
- Application ServiceがProject Serviceへの同期gRPC呼び出しを新たに持つ（Organization ServiceがProject Serviceに依存する既存パターンと同種のリスク）
- Namespace生成が非同期（Orchestratorのreconcileを待つ）になるため、Environmentを初めて使う`CreateApplication`は、Application CRD自体がNamespace-scopedであるためNamespace作成まで失敗する。呼び出し側（CLI/SDK/Web Console）に`UNAVAILABLE`での再試行の実装が必要になる
- Project Serviceの`DeleteEnvironment`/`DeleteProject`からEnvironment CRDを消す経路は本ADRでは決めていない（[application-execution-design.md](../design/application-execution-design.md) 10章）

### Risks
- OrchestratorのEnvironmentReconcilerが停止していると、Environment CRDは作成されるがNamespaceが永久に作られない状態になりうる。Application CRDはNamespace作成前には存在できないため、`CreateApplication`のエラー詳細にEnvironment CRDの`NamespaceReady` conditionを載せて可視化する（詳細は[application-execution-design.md](../design/application-execution-design.md)）

## Related

[ADR-0003](0003-crd-based-state-management.md)（CRDベースの状態管理）の対象をNamespace自体にも拡張する決定。詳細設計は[application-execution-design.md](../design/application-execution-design.md)を参照。
