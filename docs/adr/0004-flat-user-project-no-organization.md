# ADR-0004: Phase1ではOrganizationを作らずフラットなUser→Project構造にする

**Date**: 2026-09-04
**Status**: accepted
**Deciders**: lon9

## Context

IAMのスコープ階層（Organization/Project/Environment）をどこまでPhase1で作り込むかを決める必要があった。Organizationは請求統合等の要件と結びつくことが想定されるが、その要件（課金統合の具体的な形）自体がPhase1時点でまだ確定していない。

## Decision

Phase1ではOrganizationを作らず、フラットなUser→Project構造とする。RBACの唯一のスコープはProjectとし、認証済みユーザーであれば誰でもProjectを作成でき、作成者にはOwnerロールのRoleBindingが自動付与される。Environmentは権限スコープを持たず、Projectの権限がそのまま及ぶ。

## Alternatives Considered

### Alternative 1: Phase1からOrganization階層を実装する
- **Pros**: 将来の請求統合・組織単位の権限管理に先んじて対応できる
- **Cons**: Organizationの要件（課金統合の具体的な形）が未確定な状態での設計になり、後で前提が崩れるリスクが高い
- **Why not**: YAGNI。要件が固まっていない段階で移行設計まで先取りすると、Phase5着手時に手戻りが発生する可能性が高い

## Consequences

### Positive
- Phase1のスコープが単純化され、認証・RBACの実装に集中できる
- Project作成に事前条件（Organization membership等）が不要になり、オンボーディングが単純

### Negative
- Organization復活時（Phase5）に、既存Project/RoleBindingの移行設計が別途必要になる

### Risks
- Organization要件が固まった際、Project単位カスタムロールの扱い（[iam-service-design.md](../design/iam-service-design.md) 4章）等、複数箇所の再設計が連鎖する可能性がある。移行設計は意図的に保留されており、Phase5着手時に改めて検討する

## 追記（2026-09-07）

Organizationを実装する際の配置先（Project Serviceに統合するか、独立したサービスにするか）は本ADR時点では未決定だったが、[ADR-0021](0021-organization-as-separate-service.md)で「独立したOrganization Serviceとして実装する」ことを決定した。
