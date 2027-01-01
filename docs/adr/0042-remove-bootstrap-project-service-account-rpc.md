# ADR-0042: `BootstrapProjectServiceAccount` RPC・CLIサブコマンド・SDKメソッドを削除する

**Date**: 2026-09-16
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[ADR-0026](0026-generalize-internal-service-account-creation.md)は、内部ServiceAccountの作成を`CreateInternalServiceAccount`として汎用化する一方、既存の`BootstrapProjectServiceAccount`（"project-service"専用に固定された、旧来のRPC）自体は「意図的に変更しない」と明記していた——`createOrFindServiceAccountByName`という同じヘルパーをname="project-service"固定で呼ぶだけの薄いラッパーとして残す判断だった。

その後、Operator Console側は`BootstrapProjectServiceAccountPanel`を廃止し、`CreateInternalServiceAccountPanel`（呼び出し元がnameを入力する汎用パネル）に一本化済みである（[create-account-dialog.tsx](../../web/operator-console/src/features/trusted-system-services/create-account-dialog.tsx)のコメントが明記）。つまりOperator Console・CLI・SDKのいずれも、実際にはProject Serviceのアカウントを`CreateInternalServiceAccount(name="project-service")`で作れる状態にありながら、`BootstrapProjectServiceAccount`という全く同じ処理を行うだけの並行RPC・CLIサブコマンド（`minerva-operator bootstrap project-service-account create`）・SDKメソッドが未使用のまま残っていた。

このRPCは外部非公開のネットワーク境界でのみ保護される内部専用サービス（[ADR-0022](0022-iam-platform-admin-network-boundary.md) Decision 3、公開Traefik routeに乗らない）であり、この呼び出し元は全てこのリポジトリ内（Go SDK・Operator CLI・Operator Console）に閉じている。外部の未知の呼び出し元を気にする必要がない。

## Decision

`BootstrapProjectServiceAccount` RPC（および`BootstrapProjectServiceAccountRequest`/`Response`メッセージ）、対応するCLIサブコマンド`minerva-operator bootstrap project-service-account create`、Go SDKメソッド`platformadmin.Client.BootstrapProjectServiceAccount`を削除する。Project Serviceのアカウントも含め、全ての内部ServiceAccount作成は`CreateInternalServiceAccount`（`minerva-operator service-accounts create --name=<name>`）に一本化する。

`RotateProjectServiceAccountSecret`は変更しない——このRPCは元々`service_account_id`を引数に取る汎用実装であり（名前に反してProject Service専用ではない）、`CreateInternalServiceAccount`のような汎用の代替が既に存在するわけではないため、削除の対象外とする（この命名の不正確さ自体は、後日[ADR-0043](0043-rename-rotate-project-service-account-secret.md)で`RotateServiceAccountSecret`への改称として別途対応した）。

## Alternatives Considered

### Alternative 1: 現状維持（ADR-0026の元の判断を維持する）
- **Pros**: 破壊的変更が一切ない。リスクゼロ
- **Cons**: 全く同じ`createOrFindServiceAccountByName`ロジックを、呼び出し元が皆無になった専用RPC経由で呼ぶ経路を残すだけで、DRYに反する。ADR-0026自身がNegativeとして挙げていた「追跡すべきRPC数の増加」を無駄に温存する
- **Why not**: Operator ConsoleはすでにCreateInternalServiceAccountへ移行済みで、このRPCを実際に呼ぶクライアントが repo 内に存在しない。維持する理由がない

### Alternative 2: 即削除せず、proto上でdeprecatedマークを付けて1リリース周期様子見する
- **Pros**: 未知の外部呼び出し元への配慮
- **Cons**: このRPCは`IamPlatformAdminService`という外部非公開の内部専用サービスであり（ADR-0022 Decision 3、公開Traefik routeに絶対乗せない設計）、そもそも外部の未知の呼び出し元が存在し得ない。Go SDK・CLI・Operator Consoleという全ての呼び出し元はこのリポジトリ内で把握・同時更新できる
- **Why not**: 外部互換性を守る実益が無い状況で猶予期間を設けるのは無駄な儀式

## Consequences

### Positive
- Project Serviceを含む全ての内部ServiceAccount作成が`CreateInternalServiceAccount`一本になり、`IamPlatformAdminService`のRPC数が1つ減る（ADR-0026が8個に増えたことをNegativeとして記録していたうちの1つを差し戻す）
- CLIの`minerva-operator bootstrap`配下は本来の「一度きりのブートストラップ操作」（seed-iam-permissions、project-service-accountのrotate-secret）に絞られ、"project-service専用のcreate"という重複した入口が無くなる

### Negative
- README.md・過去のTDD evidenceドキュメントが記述していた`make bootstrap-project-service-account`ワークフローは`minerva-operator service-accounts create --name=project-service`に置き換わる。オペレーターの手順書更新が必要
- 破壊的変更: 万が一このリポジトリ外に`platformadmin.Client.BootstrapProjectServiceAccount`を呼ぶコードが存在した場合は動かなくなる（Context section の通り、この可能性は極めて低いと判断した）

### Risks
- `createOrFindServiceAccountByName`の分岐カバレッジ（ページネーション追跡・異なる名前の無視・List/Createエラー伝播）は、削除された`BootstrapProjectServiceAccount`向けテストが担っていた分をそのまま`CreateInternalServiceAccount`向けテストに移植し、リグレッションなく維持した([internal_service_account_test.go](../../services/iam/admin/internal_service_account_test.go))
