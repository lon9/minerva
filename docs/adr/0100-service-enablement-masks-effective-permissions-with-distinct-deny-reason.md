# ADR-0100: 未有効のOPT_INサービスの権限をIAMの実効権限から落とし、拒否理由を「未有効」と「権限不足」に区別する

**Date**: 2026-10-07
**Status**: accepted
**Deciders**: lon9, Claude
**Amends**: [ADR-0030](0030-project-service-enablement.md)・[ADR-0075](0075-service-lifecycle-declaration-in-service-operator-contract.md) Decision 5（テナントRPCの「利用時の検査は、そのサービス自身が行う」を、OPT_INサービスについてはIAMの権限判定へ移す。ソフト依存の検査は従来どおり各サービスが行う）、[ADR-0076](0076-service-enablement-policy-core-always-on-workload-opt-in.md)、[ADR-0090](0090-nats-jetstream-for-platform-state-events-and-project-state-authz.md)（同じ経路を、有効化の状態にも使う）

## Context

Storageは`OPT_IN`と宣言している（ADR-0076）が、`CreateBucket`などのテナントRPCは`requirePermission`だけを通り、そのProjectで有効化済みかを見ない。有効化の状態（`project_service_enablements`）は、依存関係の検査・削除カスケード・Environment削除フックにしか使われておらず、有効化していなくても、`storage.buckets.write`を持つ主体はバケットを作れる。他のOPT_INサービスにも同じ漏れがある。

各サービスがProject Serviceへ同期で問い合わせると、Project Serviceへの実行時依存とサービスごとのキャッシュ実装が増える（ADR-0074案1、ADR-0090 Alternative 3と同じ理由）。IAMの認可経路はすでにL1（Node Agent）・L2（Redis）の多層キャッシュを持ち、ADR-0090がProjectの状態をそこへ織り込む先例を作った。

利用者から見て「権限がない」と「サービスが未有効」は、対処が違う（前者は管理者への依頼、後者は`EnableService`）。`PermissionDenied`に潰すと、利用者は原因を知れない。

## Decision

### 1. 有効化の状態を、IAMの実効権限の計算に織り込む

実効権限のL3（キャッシュミス）計算で、そのProjectで有効化されていないOPT_INサービスの権限を落とす（ADR-0090 Decision 5の`applyProjectState`の隣に`applyServiceEnablement`を置く）。

- 権限が属するサービスは、`permissions.service`で決まる。OPT_INかどうかは、`trusted_system_services`の`enablement`（ADR-0075 Decision 2）で決まる。`ALWAYS_ON`のサービスと、レジストリに未登録のサービスの権限は落とさない
- 状態の参照はキャッシュミス時だけで、認可のホットパスに問い合わせは増えない
- Operatorは対象外（ADR-0090と同じ）
- 参照に失敗したらfail-closedとする

### 2. 有効化の状態を、ADR-0090の経路でIAMへ届ける

- Project Serviceは、`EnableService`／`DisableService`（依存の自動有効化・補償の削除を含む）のたびに、そのProjectの**有効サービスの全体**を`ProjectServicesChanged{project_id, enabled_services[], version, occurred_at}`として発行する。差分ではなくスナップショットとするのは、再生と重複・順序の入れ替わりが、`version`の比較だけで収束するため
- 発行の信頼性は、ADR-0090 Decision 3の**実装**（`projects.state_version`／`published_version`の2列による、表を足さないoutbox）と同じ形にする。`projects`に`services_version`・`services_published_version`を足し、有効化の行の書き込みと同じトランザクションで`services_version`を上げる。リレーが`services_version > services_published_version`のProjectの有効サービス全体を発行し、成功後に`services_published_version`を追いつかせる
- Subjectは`paas.project.services.<project_id>`、Streamは`PROJECT_SERVICES`（`MaxMsgsPerSubject=1`、ADR-0090 Decision 2と同じ）。有効サービスが1つもないProjectにも、無効化の結果として空集合を発行する
- IAM Adminが購読し、IAMのDBの`project_service_enablements(project_id, enabled_services, version)`に保存し（古い`version`は無視）、保存後に`InvalidateProject`を呼ぶ。購読側のConsumerは耐久・明示Ack・冪等（ADR-0090 Decision 4）
- IAMのDBに行がないProjectは「OPT_INを1つも有効にしていない」として扱う。イベントの欠落に備え、Project Serviceは有効サービスを持つProjectを、`ACTIVE`以外の再発行（ADR-0090 Decision 3）と同じ周期で再発行する

### 3. 拒否理由を区別する

`CheckPermissionResponse`に`deny_reason`（`DENY_REASON_UNSPECIFIED`／`DENY_REASON_PERMISSION_DENIED`／`DENY_REASON_SERVICE_NOT_ENABLED`）を足す。

- `SERVICE_NOT_ENABLED`は、**その主体がマスクがなければその権限を持っていた場合に限って**返す。権限を持たない主体には`PERMISSION_DENIED`を返し、Projectがどのサービスを有効にしているかを、権限のない呼び出し元に漏らさない
- この区別のため、L2の実効権限のエントリは、マスク後の権限集合に加えて、「保持しているが未有効のためマスクされた権限」の集合を持つ。L3がマスクの前後から両方を計算する
- Node AgentのL1は、キャッシュ値を`bool`から「判定（許可／権限不足／サービス未有効）」へ広げる。Node Agentは許可・拒否を自前で返すため、理由もL1が持つ
- `CheckPermissions`・`CheckPermissionForPrincipals`・`ListEffectivePermissions`は、理由を返さない（`bool`と権限キーの一覧のまま）。理由が要るのは、テナントRPCの入口の単一チェックだけで、他の呼び出し元は拒否の原因を利用者に返さない

### 4. サービス側の変換

`pkg/permcheck.Require`は、`SERVICE_NOT_ENABLED`を`CodeFailedPrecondition`に変換し、メッセージに有効化が必要なサービス名と`EnableService`を示す。`PERMISSION_DENIED`は従来どおり`CodePermissionDenied`。各サービスの`requirePermission`は、変更しない。

### 5. 障害時の挙動

- NATSの停止: 購読側は最後に受けた有効化の状態のまま動作する（fail-static、ADR-0090 Decision 6）。停止中の`EnableService`は、復旧までIAMに反映されず、有効化直後の呼び出しは`FailedPrecondition`になり得る
- IAMのDBの読み取り失敗: キャッシュミスの計算が失敗し、拒否する（fail-closed。ADR-0012）

### 6. 有効化の反映は結果整合とする

有効化の呼び出しの成功から、IAMに反映されるまでの遅れ（イベントの配送とL1のTTL 5秒）は、仕様とする。`EnableService`直後に即時の利用が要る呼び出し元（`dev-bootstrap.sh`、e2e、CLIの連続実行）は、`FailedPrecondition`の再試行か、反映の待機を行う。

## Alternatives Considered

### Alternative 1: 各サービスの短TTLインメモリキャッシュ＋Project Serviceへの問い合わせ
- **Pros**: IAMとNATSを触らない。サービス単位で入れられる
- **Cons**: 全サービスがProject Serviceに同期依存し、キャッシュ実装がサービスの数だけ増える。反映の遅れは、サービスごとのTTLで決まる
- **Why not**: ADR-0090が退けた構造と同じ

### Alternative 2: 有効化の状態を各サービスが`ListEnabledServices`で引く（キャッシュなし）
- **Pros**: 実装が最も単純
- **Cons**: リクエストごとにProject Serviceと1クエリが増え、Projectの障害が全サービスの管理APIに波及する
- **Why not**: ホットパスに他サービスの可用性を持ち込む

### Alternative 3: マスクだけ入れ、理由は区別しない
- **Pros**: protoとNode AgentのL1を変えずに済む
- **Cons**: 利用者は「権限がない」のか「未有効」なのかを判別できず、有効化を促せない
- **Why not**: 利用者の操作で解消できる拒否が、管理者への問い合わせに化ける

### Alternative 4: 拒否時だけ、有効化の状態を別途引いて理由を決める
- **Pros**: L2のエントリを変えずに済む
- **Cons**: Node Agentが拒否をL1だけで返す経路では、理由が決まらない。拒否の連打が、有効化の状態への問い合わせを増やす
- **Why not**: 理由をキャッシュ値に含める方が、経路によらず一貫する

### Alternative 5: `SERVICE_NOT_ENABLED`を権限の有無によらず返す
- **Pros**: L2に2つ目の集合を持たずに済む
- **Cons**: 権限のない呼び出し元が、拒否の理由からProjectの有効サービスを探れる
- **Why not**: 情報漏えいになる。区別は、権限を持つ主体にだけ示す

## Consequences

### Positive
- 全OPT_INサービスの漏れが、IAMの1か所で塞がる。各サービスのコードは変わらない
- 追加のコストは、キャッシュミス時の1クエリだけで、ホットパスは変わらない
- 利用者に「有効化が必要」を、`FailedPrecondition`として示せる
- 反映の遅れは、Node AgentのL1のTTL（5秒）とイベントの配送で決まり、サービスごとのTTLより短い

### Negative
- `EnableService`の反映が結果整合になる。直後の利用は、再試行か待機が要る
- IAMのDB・NATSのStream・IAM Adminの購読者・proto・L2のエントリ形式・Node AgentのL1の値が変わる、横断的な変更になる
- Storageなど、有効化を前提にしていなかった既存の呼び出し元（`dev-bootstrap.sh`、e2e、システムバケットを除くテナントのバケット作成）は、有効化の手順を足す必要がある。システムバケット（ADR-0092）はプラットフォームRPCなので、影響を受けない
- IAMが、サービスの有効化という、プロジェクト管理の関心を知ることになる

### Risks
- 有効化のイベントの欠落で、有効化済みのサービスが拒否され続ける（fail-closed）。照合の再発行と、Streamの再生で収束させる
- L2のエントリ形式の変更は、旧形式のエントリを読めなくする。pre-releaseのため、旧形式の読み取りは設けず、デプロイ時にL2を破棄する
- 権限キーの`service`とレジストリ上のサービス名が一致しない場合、マスクが効かない。`DescribeCatalog`の取り込み時に、`permissions.service`が`trusted_system_services.name`に存在することを検査する
