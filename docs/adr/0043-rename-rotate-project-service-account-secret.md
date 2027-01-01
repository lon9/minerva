# ADR-0043: `RotateProjectServiceAccountSecret`を`RotateServiceAccountSecret`に改称し、CLIを`service-accounts`配下に移す

**Date**: 2026-09-16
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[ADR-0042](0042-remove-bootstrap-project-service-account-rpc.md)で`BootstrapProjectServiceAccount`（"project-service"専用に固定されたRPC）を削除し、ServiceAccount作成を`CreateInternalServiceAccount`に一本化した。その際「`RotateProjectServiceAccountSecret`はどうか」という指摘があった。

調査の結果、createのケースとは事情が異なることが分かった: createは同じ処理をする**2つのRPC**（専用/汎用）が並存していたが、rotateは`RotateProjectServiceAccountSecret`**1つ**しか存在せず、その実装（`services/iam/admin/bootstrap_project_service_account.go`のdocコメント）は元々`service_account_id`を引数に取り、Project Service以外の任意のServiceAccountに対しても動作する汎用ロジックだった。つまり重複RPCの削除という話ではなく、「実体は汎用なのに名前だけがProject Service専用であるかのように誤解を招く」という命名の不正確さの問題である。

命名がこのままだと、新しいコード読者や別の内部サービスの開発者が「自分のServiceAccountのsecretはこのRPCでは回せない」と誤解しかねない。CLI側も`minerva-operator bootstrap project-service-account rotate-secret`という、ADR-0042でcreateサブコマンドを失った後は`rotate-secret`だけが残る中途半端なグループに置かれていた。

## Decision

以下を全て`RotateServiceAccountSecret`に改称する: proto RPC・リクエスト/レスポンスメッセージ、`services/iam/admin`の実装関数・結果型・インターフェース、Go SDK (`platformadmin.Client`)のメソッド、Connect RPCハンドラ。

CLIサブコマンドは`minerva-operator bootstrap project-service-account rotate-secret <id>`から`minerva-operator service-accounts rotate-secret <id>`へ移動する。これにより`service-accounts`配下がCreateInternalServiceAccount/ListInternalServiceAccounts/RotateServiceAccountSecretという「内部ServiceAccountの汎用操作一式」で揃い、`bootstrap`配下は本来の一度きりの操作（`seed-iam-permissions`）だけが残る。

Go実装ファイルは`bootstrap_project_service_account.go`から`internal_service_account.go`に改名し、この意図をファイル名にも反映する。

## Alternatives Considered

### Alternative 1: 名前は変えず、doc commentだけで汎用である旨を説明する
- **Pros**: 破壊的変更ゼロ
- **Cons**: 既にADR-0042時点でdoc commentには「名前に反して汎用」と書いていたが、今回ユーザー自身が「これも汎用なら不要では」と再度疑問を持った——つまりコメントだけでは命名の誤解を防げないことが実証された
- **Why not**: 名前自体がドキュメントより先に読まれる。誤解を招く名前をコメントで正当化し続けるのは根本解決にならない

### Alternative 2: RPC名は変えず、CLIサブコマンドの場所だけ`service-accounts`に移す
- **Pros**: proto/生成コードの再生成が不要
- **Cons**: CLIの入口が`service-accounts rotate-secret`という汎用な見た目になる一方、裏で呼ぶRPC名は`RotateProjectServiceAccountSecret`のままという不一致が残る
- **Why not**: 中途半端な統一はかえって混乱を招く。ADR-0042と同じ理由（ADR-0022の外部非公開ネットワーク境界により、呼び出し元は全てリポジトリ内で把握・同時更新できる）でRPC名も合わせて変えるコストは低い

## Consequences

### Positive
- RPC名・CLIサブコマンド・実装ファイル名の全てが「任意のServiceAccountに使える」という実際の挙動と一致する
- `service-accounts`コマンドグループがcreate/list/rotate-secretで完結し、内部ServiceAccountのライフサイクル操作が1箇所に揃う
- `bootstrap`コマンドグループは`seed-iam-permissions`のみとなり、本来の「一度きりのブートストラップ操作」という趣旨に戻る

### Negative
- 破壊的変更: proto RPC名・SDKメソッド名・CLIサブコマンドパスが変わるため、これらを直接呼んでいた外部コードがあれば追随が必要（ADR-0042と同じ理由で、実際の呼び出し元はこのリポジトリ内に閉じていると判断した）

### Risks
- 低リスク: ロジック自体は変更していない（`RotateKey`を呼ぶだけの薄いラッパー）。既存のGo単体テスト・CLIテスト・Operator Consoleのvitestテスト・TypeScript型チェックを全て名前変更後に実行し、グリーンであることを確認済み
