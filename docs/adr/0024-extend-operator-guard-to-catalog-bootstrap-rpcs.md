# ADR-0024: カタログ登録・ブートストラップRPC（`IamPlatformAdminService`）にもrequireOperatorガードを適用する

**Date**: 2026-09-09
**Status**: accepted
**Amended by**: [ADR-0049](0049-platform-status-via-access-token-claims.md)（ガードの**実装方式**をIAMへの問い合わせからaccess tokenのclaimに変更。本ADRの決定そのものは変わらない）
**Deciders**: lon9, Claude

## Context

[ADR-0022](0022-iam-platform-admin-network-boundary.md)は`RegisterPermission`/`RegisterPredefinedRole`（カタログ登録）と`SeedIAMPermissions`/`BootstrapProjectServiceAccount`/`RotateProjectServiceAccountSecret`/`RehomeProjectServiceAccount`（ブートストラップ操作）を`IamPlatformAdminService`に分離した際、Decision 1で「このリスナーはForwardAuth/CheckPermissionに一切依存せず」と決定し、保護をネットワーク境界（外部非公開のIngress/ルーティング境界）のみに委ねた。その後[ADR-0023](0023-operator-only-rpcs-on-platform-admin-service.md)がアクセス申請・Operator管理RPCを同サービスに追加した際、個人単位の説明責任のため`IamPlatformAdminService`全体のTraefikルーターに`minerva-forwardauth-chain`（ForwardAuth、AuthNのみ）を追加した。しかしこの変更は「ルーターにログインを要求する」だけで、各RPCハンドラ自体に`requireOperator`（`IsOperator`ベースのAuthZ）を追加するものではなかった。

その結果、`services/iam/admin/connect_platform_admin.go`の6RPC（`RegisterPermission`/`RegisterPredefinedRole`/`SeedIAMPermissions`/`BootstrapProjectServiceAccount`/`RotateProjectServiceAccountSecret`/`RehomeProjectServiceAccount`）は、ForwardAuthを通過しさえすれば——つまり**ログイン済みの任意のminervaユーザーであれば、Operatorでなくても**——呼び出せる状態のままだった。ADR-0022策定時点ではOperator Console自体が存在せず（未実装のスキャフォールドのみ）、この6RPCを実際に叩く手段はほぼ`cmd/iam-admin`のCLIフラグ経由に限られていたため、この差は実害が小さかった。

しかし本ADRと同時にOperator Consoleのフロントエンド実装（`web/operator-console`の`/bootstrap`画面）を追加し、これら6RPCをブラウザから1クリックで呼び出せるようにした。この時点で「ネットワーク境界の内側に到達できる、ログイン済みの任意のユーザー」が誰でもIAMパーミッションの再シードやProject ServiceのServiceAccountシークレットのローテーション/rehomeを実行できてしまう状態を放置するのは、ADR-0022が多層防御として意図した設計（ネットワーク境界＋個人単位の説明責任）の趣旨に反する。

## Decision

`services/iam/admin/connect_platform_admin.go`の`RegisterPermission`/`RegisterPredefinedRole`/`SeedIAMPermissions`/`BootstrapProjectServiceAccount`/`RotateProjectServiceAccountSecret`/`RehomeProjectServiceAccount`の6RPCすべてに、既存の`requireOperator`ヘルパー（ADR-0023、`IsOperator`ベース、`CheckPermission`は経由しない）を、`GrantOperator`等と同じ形で追加する。

- proto定義（`iam_platform_admin.proto`）は変更しない。振る舞いのみの変更であり、後方互換性を壊す破壊的変更ではない（呼び出し元のリクエスト/レスポンス形状は不変）。
- `cmd/iam-admin`のCLIフラグ（`-seed-iam-permissions`等）はこのガードを経由しない`admin.SeedIAMPermissions`等のGo関数を直接呼ぶため、影響を受けない——CLIはノード/サーバへのアクセス自体が既に強い信頼境界であり、ここに`IsOperator`チェックを追加する意味がない（そもそも`platform_operators`テーブルが空の初回ブートストラップ時にはOperatorが1人も存在しない）。
- この結果、初回デプロイ時のブートストラップは引き続きCLIフラグ経由でのみ可能（chicken-and-egg問題はCLIが解決する）だが、2回目以降の再シードやローテーション等の運用操作はOperator ConsoleからOperator権限を持つ人だけが実行できるようになる。

## Alternatives Considered

### Alternative 1: 現状維持（ネットワーク境界＋ForwardAuthのみ）
- **Pros**: 変更不要
- **Cons**: Operator Consoleの実装により、この6RPCが実質的に「ログイン済みなら誰でも」実行可能な状態が現実の脅威になる。IAMパーミッションカタログの意図しない再登録や、Project ServiceのServiceAccountシークレットの意図しないローテーション（`PROJECT_ADMIN_HYDRA_CLIENT_SECRET`との不一致によるProject Service全体の機能停止）を、Operator以外のTenantユーザーが引き起こせてしまう
- **Why not**: ADR-0022の多層防御という設計意図（ネットワーク境界が破られても個人単位の説明責任で被害を限定する）が、Operator Console実装後は実質的に片方の層（AuthZ相当のOperator限定）を欠いたままになる

### Alternative 2: Operator Console側のみでUIを非表示にする（クライアント側ガード）
- **Pros**: サーバ側の変更が不要
- **Cons**: `web-console-design.md`が繰り返し明記する「UI側は権限に応じた表示制御を行わず、サーバ側の認可判断が唯一の認可判断である」という原則に反する。ブラウザの開発者ツールや直接のRPC呼び出し（`buf curl`等）で容易に迂回できる
- **Why not**: クライアント側ガードは表示上の親切さでしかなく、実際の認可境界にはなり得ない

## Consequences

### Positive
- `IamPlatformAdminService`の全RPCが、Operator管理・アクセス申請系と同じ`IsOperator`基準で統一的にガードされる
- Operator Consoleの`/bootstrap`画面を安全に一般提供できる

### Negative
- `services/iam/admin/connect_platform_admin_test.go`の既存テスト（この6RPCを対象とする分）は、Operatorヘッダ/`isOperator: true`を明示的に設定するよう更新が必要だった（対応済み、TDD evidence参照）

### Risks
- CLIフラグ経由の初回ブートストラップと、Operator Console経由の以降の運用操作という2つの経路が併存する状態が恒久化する。将来どちらか一方に統一したくなった場合、CLIフラグ側は「Operatorが1人もいない」状態を救済する唯一の手段であるため、単純に削除することはできない点に注意する

## 追記（2026-09-10、[ADR-0027](0027-separate-operator-cli-sdk-and-retire-bootstrap-cli-flags.md)実装時）

上記Risksの「CLIフラグ側は『Operatorが1人もいない』状態を救済する唯一の手段」という記述を訂正する。この4フラグ（`SeedIAMPermissions`/`BootstrapProjectServiceAccount`/`RotateProjectServiceAccountSecret`/`RehomeProjectServiceAccount`）はいずれも`platform_operators`テーブルに一切書き込まない。「Operatorが1人もいない」状態を実際に救済するのは[iam-service-design.md 10.4章](../design/iam-service-design.md)の`IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL`（指定メールアドレスでの初回ログイン時に`platform_operators`へ自動登録する、`hydralogin.CallbackHandler`のプレーンなHTTPハンドラ内の処理）であり、これはCheckPermission/`requireOperator`いずれにも依存しない、この4フラグとは独立した経路である。したがって本ADRの`requireOperator`ガード適用後も、「`IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL`でログイン → 自動的にOperatorになる → `minerva-operator bootstrap ...`を実行できる」という経路が最初から機能しており、CLIフラグは「Operatorゼロ状態の救済」には元々関与していなかった。ADR-0027により、CLIフラグ自体（`cmd/iam-admin/main.go`の4フラグと対応する`run()`内分岐）は削除した。
