# ADR-0021: Organization階層はProject Serviceに統合せず、独立したOrganization Serviceとして実装する

**Date**: 2026-09-07
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[ADR-0004](0004-flat-user-project-no-organization.md)はPhase1でOrganizationを作らずフラットなUser→Project構造にすることを決定したが、Organizationが復活するPhase5でそれを**どこに実装するか**までは決めていなかった。[control-plane-architecture.md](../architecture/control-plane-architecture.md) 3章は現時点でProject Serviceの責務を「Organization → Project → Environment のテナント階層管理」と記述しており、これは暗黙にOrganizationをProject Service自身が将来取り込む前提になっていた。

[project-service-design.md](../design/project-service-design.md)の設計中、Project自体をIAMに統合すべきかを検討した際（Project ServiceがIAM Adminを呼ぶ認可の複雑さ、[ADR-0020](0020-project-service-owner-bootstrap-bypass.md)参照）、IAMのスコープを広げない（ADR-0005のAdmin/Authz分離、ADR-0017のPlatform Operator分離と同じ方針）という結論に至った。この議論の過程で、同じ理由がOrganizationとProject Serviceの関係にも当てはまることが明らかになった。

- Organizationは請求統合・組織単位のクォータ管理と強く結びつくことが想定される（ADR-0004のContext、[control-plane-architecture.md](../architecture/control-plane-architecture.md) 8章「Phase5: Billing/Metering」）
- Project Serviceの現状のスコープ（1章）はProject/Environmentの低頻度CRUDに限定されており、Metering/Billing Serviceが担う課金・利用量集計とは性質が異なる
- Project ServiceにOrganizationを統合すると、Billing/Metering連携が進むたびにProject Serviceの責務が拡大し続け、IAMを統合していたら陥っていたのと同じ「単一サービスへの責務集中」問題が形を変えて再発する

## Decision

Organization階層は、Phase5で実装する際に**Project Serviceとは独立したOrganization Service**として実装する。Project Serviceは引き続きProject/Environmentの管理のみを責務とし、Organizationを取り込まない。

- Organization ServiceはOrganizationエンティティと、Organization配下のProjectの対応関係（`organization_id`と`project_id`の関連付け）を管理する
- Project ServiceとOrganization Serviceの結合点は、IAMとProject Serviceの関係（[project-service-design.md](../design/project-service-design.md) 4章）と同様、`project_id`という文字列のみとする。DBレベルの外部キー結合は行わない
- Organizationと請求・クォータの連携（Metering/Billing Service）の詳細設計は、Phase5でOrganization Service自体の設計に着手する際に改めて行う（本ADR時点では先取りしない、YAGNI）

## Alternatives Considered

### Alternative 1: control-plane-architecture.mdの当初案通り、Project ServiceがOrganizationも管理する
- **Pros**: テナント階層（Organization→Project→Environment）全体が単一サービスに収まり、「Organization配下のProject一覧」のようなクエリがサービス間呼び出しなしで完結する
- **Cons**: Organizationが请求統合・組織単位クォータという、Project本来のCRUD責務とは異なる性質の機能を引き寄せる。Billing/Metering Serviceとの結合が深まるたびにProject Serviceの責務が際限なく拡大する
- **Why not**: ADR-0020の議論で「Projectをどこまで独立させるか」を検討した際と同じ理由。1つのサービスに異なる性質の責務（低頻度CRUD vs 課金・クォータ）を混在させない方針を、Organizationにも一貫して適用する

### Alternative 2: OrganizationをIAM側で管理する
- **Pros**: `iam-service-design.md`はすでに`users`テーブル等でPrincipal管理を担っており、Organization membershipもPrincipal関連の情報として捉えられなくはない
- **Cons**: ADR-0017がPlatform Operator権限をIAMのRBACから意図的に切り離した理由（IAMのスコープをAuthN/AuthZに限定する）とまったく同じ理由で不適合。Organizationは認可の話ではなく、請求・組織構造の話である
- **Why not**: IAMのスコープをこれ以上広げない方針を一貫させる

## Consequences

### Positive
- Project Serviceのスコープが将来にわたって「Project/Environmentの低頻度CRUD」に留まり、ADR-0020で整理した認可設計（ブートストラップ特例の対象が拡大しない）や実装規模が安定する
- IAM（AuthN/AuthZ）、Platform Operator（インスタンス運用）、Project Service（Project/Environment）、Organization Service（組織・請求単位、Phase5）という、性質の異なる責務が一貫してサービスごとに分離される
- 将来Billing/Metering Serviceとの結合を深める際、その影響がProject Serviceに及ばない

### Negative
- Organization→Projectの一覧取得のような操作が、Organization ServiceからProject Serviceへのサービス間呼び出しを必要とする（IAMとProject Serviceの関係で既に許容している設計パターンの再利用ではあるが、サービス間呼び出しの箇所が1つ増える）
- `control-plane-architecture.md`のサービス一覧・レイヤー図の更新が必要（本ADRの一部として実施済み）

### Risks
- Organization Service自体の詳細設計（データモデル、Project/Environmentとの結合方式、Metering/Billing Serviceとの連携）はPhase5まで未着手のまま。ADR-0004と同様、要件が固まっていない段階での先取り設計はしない（YAGNI）
