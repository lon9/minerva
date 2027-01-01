# ADR-0156: configは、利用者の代わりに内部RPCでSecretの値を読む

**Date**: 2026-12-13
**Status**: accepted
**Deciders**: リポジトリ所有者

## Context

`ConfigRevision`の`secret_refs`は、MCPからは指定できなかった。`config-admin`は利用者のトークンを公開Gatewayに転送して値を読むが、MCPクライアントのトークンはツールのRPCしか呼べない（[ADR-0034](0034-mcp-adapter-streamable-http-oauth-resource-server.md)）。`AccessSecretVersion`はツールではないので拒否される。

一方、MCPだけを使うエージェントが値を間接的に読む経路は、すでにある（2026-12-13、コードで確認。実行はしていない）。

- 人が作った`secret_refs`付きのConfigを指すReleaseを作り、アプリに値をログへ出させる（書き込み権限で可能）
- `secret.versions.access`を持つ利用者のエージェントは、ServiceAccount、RoleBinding、Workload Identityの紐付けをMCPで作り、アプリから読ませる（`CreateRoleBinding`は自分が持つ権限しか配れない）

指定を拒んでも値は守れず、利用者の手間が増えるだけである。

## Decision

1. MCPから`secret_refs`を指定できるようにする。必要な権限は今と同じ`secret.versions.access`
2. `secret`に内部専用の`SecretPlatformService.AccessSecretVersionOnBehalf`を足す。呼べるのは信頼済みサービス`config`だけで、内部entryPointにしか載せない
3. `config`は自分のトークンで呼び、利用者のトークンを`Minerva-Subject-Authorization`で渡す。`secret`がそれを検証し、権限の確認、呼び出し頻度の上限、監査を利用者に対して行う。MCPのトークンには、`CreateConfigRevision`を呼べるscopeも要る
4. 公開Gatewayを通す読み出し（`CONFIG_ADMIN_SECRET_URL`）は削除し、CLI・Consoleからの指定も同じ経路にする
5. MCPのトークンで`AccessSecretVersion`を直接呼ぶことは、今後も拒否する

## Alternatives Considered

### Alternative 1: 指定できないままにする
- **Pros**: 変更が無い。1回の呼び出しで値をアプリに渡すことはできない
- **Cons**: Secretを使うアプリの設定は人が行う必要がある
- **Why not**: 上の間接的な経路が残るため、守れる範囲がほとんど無い

### Alternative 2: MCPのトークンに`AccessSecretVersion`を許可する
- **Pros**: 内部RPCが要らない
- **Cons**: エージェントが値を直接読め、値がLLMの文脈に入る
- **Why not**: 「参照できる」と「読める」を分けたい

### Alternative 3: `config`に利用者なしでSecretを読む権限を持たせる
- **Pros**: トークンの転送が要らない
- **Cons**: `config`が侵害されると、全ProjectのSecretが読める
- **Why not**: 利用者のトークンが要る形なら、侵害されても読めるのはその間に届いた利用者の範囲にとどまる

## Consequences

### Positive
- エージェントが、Secretを使うアプリを最後まで設定できる
- 値はエージェントにも公開Gatewayにも返らない

### Negative
- `config-admin`と`secret-admin`の間に内部RPCとTraefikの経路が1つ増える
- `secret_refs`には内部entryPointの設定（`CONFIG_ADMIN_SECRET_PLATFORM_ADDR`）が要る

### Risks
- 利用者の権限を持つエージェントは、1回の呼び出しで値をアプリに渡せる。監査ログに利用者と`client_id`、`via: config`が残る。エージェントごとに権限を絞る仕組みは、作業単位の資格情報（[ADR-0155](0155-agents-are-primary-users-of-tenant-services.md)の決定7）で扱う
