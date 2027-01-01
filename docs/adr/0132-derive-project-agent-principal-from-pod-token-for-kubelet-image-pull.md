# ADR-0132: kubeletのイメージpullは、PodのServiceAccountトークンからProject単位の主体（Project agent）を導出し、CheckPermissionに一本化する

**Date**: 2026-11-11
**Status**: accepted
**Deciders**: lon9, Claude
**Amends**: [ADR-0073](0073-container-registry-as-independent-project-scoped-service-with-token-auth.md) Decision 4のうちkubeletのpull資格情報の部分、およびDecision 8（マルチクラスタのkubelet pull）の全体

## Context

[ADR-0073](0073-container-registry-as-independent-project-scoped-service-with-token-auth.md) Decision 4・8は、kubeletのpullを「ノードのcontainerdに置く静的な読み取り専用資格情報」（クラスタごと）で行い、他Projectのイメージの共有はクラスタ単位の信頼済みシステムサービス`registry-kubelet-<cluster_id>`への判定で表す方式だった。次の問題がある。

- **ノードは複数Projectで共有される**。パブリッククラウドのマネージドKubernetesが「ノードのID単位でpull」できるのは、ノードが1顧客に専有されているからである。Minervaのノードには複数のProjectのPodが載るので、ノードやクラスタの資格情報では「どのProjectのPodか」を表せず、漏洩時は全Projectのイメージの読み取りになる
- **PodのProjectをIAMの主体として表せない**。そのため、同一Projectの判定をIAMの外で短絡し、他Projectの共有には別の主体（クラスタ単位の信頼済みSA）を流用することになり、判定が2系統に分かれる
- **信頼済みSAを、テナント向けの共有の主体に使うことになる**。`trusted_system_service`は真偽値で許可リストがなく、プラットフォームRPCに届く（2026-09-25に分離を見送った理由）。クラスタ代表のSAを共有の主体に流用すると、サービスの認証用の仕組みにテナント向けの認可が混ざる
- 配布とローテーションが手作業で、ノードごとの資格情報を管理し続ける必要がある

Kubernetes v1.34以上のkubeletは、credential providerへPodのServiceAccountトークンを渡せる（KEP-4412）。実機検証（kind v1.37.0、2026-11-09）で、プラグインはイメージ、ServiceAccountの注釈、Podのトークン（`aud`・`sub`・namespace・Pod・SA・ノード、有効期限約1時間）を受け取れた。Projectが判定に使えるのは、トークンから分かるNamespaceだけである。

## Decision

### 1. kubeletのpullは、PodのSAトークンを`registry-admin`の`/token`に提示する方式にする

kubeletはpullのたびに、credential providerへそのPodのSAトークン（pull専用のaudience）を渡す。プラグインはそれを`registry-admin`の`/token`に提示し、返った短命トークン（既定5分、`pull`のみ）をkubeletに返す。zotの検証は従来どおり署名の確認だけである。静的なpull資格情報は、ノードにもSecretにも置かない。

audienceは、アプリが呼び先ごとに使い分けるものとは別の、pull専用の値にする。汎用のaudienceにすると、WorkloadIdentityBindingを持つSAのpull用トークンがMinerva APIの交換に使えてしまう（[ADR-0063](0063-workload-identity-federation-consolidated-in-iam.md)）。

### 2. トークンの検証はIAMが行う。WorkloadIdentityのBinding・Exchangeは使わない

`registry-admin`は自分でトークンを検証せず、IAMのtrusted専用の検証RPCに渡す。IAMは、Project Serviceのクラスタ一覧にあるissuerとJWKSのURL（各クラスタのOIDC discovery、`K8sJWKS`、[ADR-0097](0097-multi-cluster-workload-clusters-for-execution-platform-scale.md)）で`iss`・`aud`・署名を検証する。Hydraは関与しない。`ExchangeWorkloadIdentityToken`は使わない（Bindingはオプトインで、Jobや`Build` Podなどpullする全Podには向かないため）。

### 3. 検証RPCは、Project単位の主体（Project agent）を導出して返す

検証RPCは、検証済みトークンの`iss`（クラスタ）と`sub`（Namespace、SA）から、**Project agent**を導出して返す。

- 表現は`project-agent:<project_id>`とする。**保存されたServiceAccountではなく、資格情報を持たず、Hydraのclientもない**。IAMが検証済みトークンから導出したときだけ存在し、Bearerとして提示することはできない
- `trusted_system_service`ではない。プラットフォームRPCは呼べず、IAMの`CheckPermission`の主体にだけなる
- RoleBindingの主体の種類に`project-agent`を加える。RoleBindingは対象Projectを持つので、付いた権限が及ぶのはそのRoleBindingのProjectのリソースだけである（自Projectの`project-agent`には自Projectの、他Projectの`project-agent`には、7節の共有で持ち主が付けたProjectの）。付与できるロールを`project-agent`向けに絞る制限は設けない: `project-agent`はBearerとして提示できず、`CheckPermission`の主体になるのはIAMが導出したときの`registry-admin`の判定だけなので、広いロールを付けても使い道がない。付与には他の主体と同じ昇格検証（付与者が、そのロールの全権限を対象Projectで持つこと）が掛かる。将来、`project-agent`を主体にする判定を他のサービスに広げるときに、付与できるロールの絞り込みを再検討する
- 導出は`registry-admin`ではなくIAMが行う。`registry-admin`はIAMの返した主体を、そのまま`CheckPermission`に使う

### 4. Namespace→Projectの引きは、クラスタとNamespaceの組で検証する

NamespaceはOrchestratorが`env-<environment_id>`（UUID）として払い出す。IAMは、このNamespaceから取り出したEnvironment idを、Project Serviceの`environments`から引き、`project_id`とProjectの配置クラスタ（`projects.cluster_id`）を得る（既存の`Get`が両方を返す）。**トークンの`iss`が指すクラスタと、そのProjectの配置クラスタが一致するときだけ**、Project agentを導出する。`env-<UUID>`の形でないNamespace（`kube-system`など）は拒否する。一致しない、または引けない場合は拒否する（fail-closed）。

これは、あるクラスタが侵害されても、別のクラスタに配置されたProjectのNamespaceを名乗れないようにするための条件である（クラスタ単位のJWKSで署名は検証されるが、Namespaceの帰属は署名では分からない）。SAの注釈は判定の根拠にしない。

### 5. 判定は`CheckPermission`に一本化する。同一Projectの短絡はしない

`registry-admin`は、要求された各scopeのリポジトリ`<project_id>/<repo>`について、`CheckPermission(project-agent:<podのProject>, registry.repositories.read, <リポジトリのProject>)`を呼び、許可のときだけ`pull`を返す。許可されなければ空のactionで返す（fail-closed）。`push`は返さない。

自Projectのリポジトリを読めるのは、Project作成時に自動で付くRoleBindingによる。そのProjectの`project-agent`に、読み取り専用の事前定義ロールを付ける（[ADR-0030](0030-project-service-enablement.md)と同じく、サーバー側が自己申告で付与する。付与の実装箇所とロール名は実装時に決める）。

この自動付与は、[ADR-0063](0063-workload-identity-federation-consolidated-in-iam.md) 5節の「既定は無権限」の例外ではない。同節が無権限とするのは、アプリのコードが**自分のトークンで**Storage・RPCを呼ぶ経路（WorkloadIdentityBinding）である。pullはkubeletが行い、アプリのコードはトークンを使えない（`project-agent`はBearerとして提示できない）。また、権限は自Projectのイメージの読み取りだけで、ADR-0030・0055と同じ「サーバー側の自己申告付与」に分類される。

### 6. 監査には、導出元のNamespaceとSA名を残す

トークン発行の監査（ADR-0073 Decision 3の5）に、`project-agent:<project_id>`に加えて、検証済みトークンから得た**クラスタ・Namespace・K8sのSA名**を記録する。OrchestratorはApplicationごとにSA名を`app.Name`にするため（`application_workload.go`）、IAMの主体はProject単位でも、どのApplicationのPodがpullしたかは監査ログから追える。

### 7. 別Projectのイメージの共有は、持ち主のProjectが相手のProject agentに付与する

別Projectのイメージを使う場合、**そのリポジトリの持ち主のProjectが**、相手の`project-agent:<project_id>`に`registry.repositories.read`のRoleBindingを付ける。付与できるのは、対象Projectで通常のRoleBindingを作成できる主体であり、権限昇格の検証（RoleBindingの対象と権限の検証）の対象になる。取り消しはRoleBindingの削除で、IAMのキャッシュTTLで効く。

Projectが自分自身の`project-agent:<project_id>`に持つRoleBinding（Registryが`OnProjectServiceEnabled`で付与するpuller）は、システム管理として`DeleteRoleBinding`が拒否する（`system_managed`も立つ）。削除を検知して付け直す仕組みがなく、消すとそのProjectの全Applicationがpullできなくなるため。他Projectのagentへの共有は所有者が取り消せるので、対象外。

Build作成時の`existing_image`検査（旧`ErrOwnRegistryImageOutsideProject`）は、呼び出し元のProjectの`project-agent`がそのリポジトリを読めるかをIAMで確認する検査に置き換える。読めないBuildは作成時に失敗させ（FailedPrecondition）、実行時の`ImagePullBackOff`として初めて分かる状況を避ける。このとき、サーバー側が自動で共有を付与することはしない。

**他Projectのイメージはdigest指定（`name@sha256:...`）のみ受け付ける**（2026-11-12決定、実装済み）。build-controllerは、Buildの Projectに RoleBindingがあるリポジトリでしかpullトークンを取れず、他Projectのリポジトリのtagをdigestに解決できない。解決のために信頼済みSAがProjectの代理で動く新しい経路を作ることは、8節の方針に反する。digest指定なら解決が要らず、tagが後から動いてReleaseの中身が変わることもない。tag指定は作成時とcontrollerの両方でInvalidArgument（controllerはReason `SharedImageNotPinned`でBuildを失敗させる）。実在の確認はせず、pull時にregistry-adminが同じ判定を再度行う。

### 8. 信頼済みSAの役割は変えない。pullの主体としては使わない

`registry-kubelet-<cluster_id>`の信頼済みシステムサービスは、pullの認証にも共有の主体にも使わない。サービスが自分の資格情報でProjectの代理として動く経路（build-controllerのpush、[ADR-0098](0098-service-group-role-grants-with-declared-grantable-roles.md)のサービスグループへのRoleBinding）は、今のまま信頼済みSA＋ProjectごとのRoleBindingで行う。Project agentは、**Podが起点で、呼び出し元が資格情報を持たない場合**にだけ使う。

### 9. ノードと障害時

- ノードのRBACに、audienceを許可するClusterRole（`resources: ["<audience>"]`、`verbs: ["request-serviceaccounts-token-audience"]`）を`system:nodes`に結んで置く。`resourceNames`にaudienceを書くとAPIサーバーに拒否される（実機で確認）
- kubeletの`CredentialProviderConfig`にプラグインと`tokenAttributes`（`cacheType: ServiceAccount`）を設定し、プラグインのバイナリを置く。配布は運用側の責務とし、RUNBOOKに記載する。Kubernetes v1.34以上が要件になる
- `registry-admin`またはIAMが止まると、新規PodのpullがImagePullBackOffになる。pull済みのイメージで動く既存のPodは影響を受けない。Hydraは経路に入らない
- 漏洩時に取れるのは、ノード上のPodのSAトークンだけである（NodeAuthorizerが他のPodのSAへの発行を拒否する）。トークンは約1時間で切れ、導出される主体はProject単位である

### 10. 廃止するもの

kubelet用の静的資格情報のSecret（`registry-kubelet-pull*`）とそのローテーション手順、ノードのcontainerd設定への資格情報の配布、`REGISTRY_KUBELET_*`の設定、`AuthorizeReadOnly`のクラスタ一致判定、`registry-kubelet-<cluster_id>`の信頼済みシステムサービスの登録、`ProjectClusters`（他に使われなければ）。互換用の経路は残さない（AGENTS.mdの方針）。

## Alternatives Considered

### Alternative 1: ApplicationごとにIAMのSAを自動作成し、K8sのSAとBindingする
- **Pros**: どのApplicationが pull したかをIAMの主体の単位で追える。Applicationごとに権限を絞れる
- **Cons**: Applicationごとに IAMのSA・Binding・RoleBindingが増え、作成・削除に連動する。JobやBuild PodにはApplicationのSAがなく、別の仕組みが要る。ADR-0063 5節の「既定は無権限」の例外を作る
- **Why not**: 隔離の単位はProjectで足りる。監査の粒度は、6節のNamespaceとSA名の記録で得られる。省リソースの方針（2026-09-09）にも合わない

### Alternative 2: ProjectごとにIAMのSAを1つ作り、K8sのSAをBindingする
- **Pros**: RoleBindingはProjectに1つで済む
- **Cons**: Projectの粒度はこの案と同じなのに、K8sのSAごとにBindingが要る。Job・Build Podの対応も要る
- **Why not**: 本ADRの方式と同じ粒度を、より多くのリソースで実現するだけで、得るものがない

### Alternative 3: ADR-0073 Decision 8の改訂案を維持する（同一Projectは短絡、他Projectはクラスタ単位の信頼済みSA）
- **Pros**: IAMの主体モデルを変えずに済む
- **Cons**: 判定が2系統になる。サービスの認証用の信頼済みSAが、テナント向けの共有の主体を兼ねる。共有の粒度がクラスタ単位で粗く、クラスタ内の他のProjectのPodにも共有が及ぶ
- **Why not**: 隔離の単位をProjectに揃えられない

### Alternative 4: クラスタごと・ノードごとの静的資格情報を維持する
- **Pros**: プラグインの導入とKubernetes v1.34以上の要件が要らない
- **Cons**: 漏洩時の影響がクラスタ内の全Projectに及ぶ。配布とローテーションが手作業。他Projectの共有を表せない
- **Why not**: ノードが複数Projectで共有されるので、ノード単位の識別は成り立たない

## Consequences

### Positive
- 同一Projectも別Projectも、同じ`CheckPermission`の経路で判定される。例外規則が無い
- 隔離の単位がProjectに揃い、共有も持ち主Projectの明示的なRoleBindingになる（所有者主導）
- Application・Binding・Hydraのclientなど、ワークロードごとに増えるリソースが無い。Job・Build Podを含む全Podに同じ規則が使える
- 静的資格情報、ノードへの配布、ローテーションが無くなる。ノード侵害の影響が、そのノード上のPodのProject単位に限られる
- 監査にNamespaceとSA名が残るので、Applicationまで追える
- Project削除のカスケードで、`project-agent`を主体とするRoleBindingと、そのProjectを対象とするRoleBindingをまとめて消せる

### Negative
- IAMのRoleBinding主体に`project-agent`という種類を足す変更が要る（スキーマ、キャッシュのキー、Consoleの表示、`principal_id`の扱い）
- Namespace→Project・クラスタの対応が、判定の信頼の根拠になる。引きを誤ると他Projectの主体を名乗れる
- credential providerのプラグインを全ワークロードノードに配布する運用作業が発生する。Kubernetes v1.34以上が要件
- Applicationごとの最小権限（そのApplicationのリポジトリだけpull）は表せない。必要になった時点で別途扱う

### Risks
- **導出する主体の悪用**: `project-agent`は資格情報を持たず、導出はIAM内に限る。Bearerとして受け付けるコードパスを作らない。検証RPCはtrusted専用にし、テストで固定する
- **削除後のNamespace**: Environment idはUUIDで再利用されないので、別のProjectが同じNamespaceを名乗ることはない。削除されたEnvironmentは行が引けず拒否される（fail-closed）。引きのキャッシュは短いTTLにするだけでよい
- **SAの種類が混在する**: Applicationは`app.Name`のSAを使うが、Job（`job_workload.go`）・Function・Build PodはSAを指定せず、Namespaceの`default`SAになる。導出はNamespaceだけを使い、SA名は監査に記録するだけなので、判定には影響しない。SA名で分岐するコードを書かない
- **`AutomountServiceAccountToken: false`のPod**: オーケストレーターはPodにトークンをマウントしない。kubeletはマウントとは別にTokenRequestでトークンを取得するため、マウントしないPodでもcredential providerはトークンを受け取れる（kind v1.37.0、2026-11-11に`automountServiceAccountToken: false`のPodで`aud`・`sub`・Pod名を確認）。マウントの有無は影響しない

## Related

- [ADR-0073](0073-container-registry-as-independent-project-scoped-service-with-token-auth.md): 本ADRが置き換える対象（Decision 4・8）
- [ADR-0063](0063-workload-identity-federation-consolidated-in-iam.md)、[ADR-0067](0067-workload-identity-token-exchange-via-hydra-jwt-bearer-grant.md): Workload Identity。検証の仕組み（`K8sJWKS`）だけを共有し、Binding・Exchangeは使わない
- [ADR-0097](0097-multi-cluster-workload-clusters-for-execution-platform-scale.md): マルチクラスタ。issuerとJWKSのURLの所在
- [ADR-0030](0030-project-service-enablement.md)、[ADR-0055](0055-notification-fanout-role-binding-instead-of-platform-admin-bypass.md)、[ADR-0098](0098-service-group-role-grants-with-declared-grantable-roles.md): 自己申告のRoleBinding付与。サービスのProject代理の経路は変えない
- [ADR-0020](0020-project-service-owner-bootstrap-bypass.md)、[ADR-0025](0025-trusted-system-service-role-binding-registry.md): 信頼済みSA。本ADRでは、pullの主体として使うのをやめるだけで、役割は変えない
