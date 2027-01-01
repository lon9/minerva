# ADR-0114: Functionのソースを`inline`としてBuild CRDに持たせ、Web Consoleで編集して`DeployFunction`で反映する

**Date**: 2026-10-17
**Status**: accepted
**Deciders**: lon9

## Context

Functionのコードを入れる経路は、git URL・既存イメージ・tarball（`tarball_object_ref`）の3つで、Web Consoleでコードを書いて試すことはできない。AWS Lambda・Google Cloud Functions・Cloudflare Workersはいずれもコンソール内のエディタで小さな関数を編集できる。minervaでも「試す・直す」用途のインライン編集を足したい（ADR-0113で試し実行は既にある）。

制約:
- 状態の正はCRD（ADR-0003・ADR-0082）。FunctionVersionは不変で、`buildRef`でBuildを参照する（ADR-0109）。Functionの専用DBテーブルは作らない。
- Build Podはgitソースしか扱えない。tarballは意図的に未対応で（`ErrUnsupportedSource`）、実装するにはStorage Service（SeaweedFS）の取得経路が要る。
- 省リソースを優先する（技術選定基準）。
- 未リリースなので互換性は考えない。

## Decision

1. **`BuildSource`に`inline`バリアントを足す。** `InlineSource{files: [{path, content}]}`。UTF-8のテキストのみ。上限は**16ファイル・合計64 KiB・パス128文字**（CRDは件数・パス長・1ファイル64 KiBを、合計はサービス側が検査する）。FunctionVersionが参照するBuildにソースが残るため、Versionごとにソースを復元でき、ロールバック時にコードも戻る（Buildの`spec`は作成後不変）。
2. **`inline`を作れるのは`DeployFunction`だけにする。** 公開の`BuildService.TriggerBuild`は`inline`を拒否する。Application向けの需要は無いので、攻撃面を増やさない。`DeployFunction`の`source`が`inline`のとき、`entry_point`と`runtime`は必須（git/tarballと同じ）。
3. **Build Podはソースを`ConfigMap`経由で渡す。** build-controllerが`<build>-src`（`ownerReferences`でBuildに紐づく。git資格情報の`<build>-git`と同じ方式）を作り、キーは`f0`、`f1`…とする。Podのvolumeは`items`でキーを元のパスに対応づけ、`clone`ステップの代わりに`materialize`ステップが`/workspace`へコピーする。ConfigMapのキーに`/`は使えないが、`items.path`には使えるため、展開用のtarやStorageは不要。ConfigMapの読み取りはキャッシュを使わない直接読み取り（クラスタ全体のConfigMap informerを作らない）で、`materialize`ステップの終了後に削除する（保持中のBuildに平文のコピーを残さない）。以降のビルド・pushステップとgVisor・非root・PSS restrictedの構成は変えない。tarballは未対応のまま残し（YAGNI）、`DeployFunction`は後でBuildが失敗するのを避けるため`tarball`を`INVALID_ARGUMENT`で拒否する。
4. **パスを検証する。** 相対パスのみ。空・`.`の要素、`..`で始まる要素、先頭`/`、`\`、制御文字、重複、ファイルとディレクトリの同名を拒否する（`..`で始まる要素は、ConfigMap volumeの`items.path`をAPIサーバーが拒否するため。envtestで確認済み）。コンテンツはUTF-8として妥当であること。ConfigMapに入れるのは通常ファイルのみで、シンボリックリンクは作れない。検証はfunction-adminと、CRDのCEL（件数・長さ）の二段にする。
5. **ソースの読み出しは新RPC`GetFunctionSource`。** `version_id`が空なら現在のVersion。`FunctionVersion.spec.buildRef`→`Build.spec.source.inline`を読み、`files`・`runtime`（`buildEnv`の`GOOGLE_RUNTIME`）・`entry_point`を返す。inlineでないVersionは`FAILED_PRECONDITION`。認可は`function.versions.read`。ソースに秘密を書かないこと（秘密は`config_ref`）をUIとドキュメントに明記する。`GetBuild`・`ListBuilds`が返すinlineソースにはファイルのパスだけを入れ、本文は入れない（`builds.read`だけでコードを読めてしまうのを避け、一覧の応答も小さく保つ）。
6. **反映は「保存＝デプロイ」。** Consoleのエディタは`DeployFunction(inline)`を呼ぶ。ビルドは非同期（数分）で、成功すると既存の`DeployReconciler`がVersionを作ってActivateする（ADR-0102。`useLiveRefetch`で進捗を追う）。ビルドが失敗しても現在のVersionは変わらない。保存前の下書きはブラウザの`localStorage`にだけ置く（閲覧者ごとの利便性。サーバーには持たない）。
7. **エディタは軽量なCodeMirror 6を使う。** Monaco（数MB）は使わない。Functions画面を開いたときに遅延読み込みし、言語はJavaScript・Python・Go（`.json`はlegacy mode）。**GoはFunctions Frameworkに依存しない素の`net/http`ハンドラとして扱う**: Framework for Goの`go.sum`は約177 KBで64 KiBに収まらないが（実測。`scripts/spike/faas/s5/go/go.sum`）、素のハンドラは`go.mod`のみで`go.sum`が要らず（gitソースで実機確認済み）、Buildpacksもその形を受け付ける。このためConsoleの雛形は`function.go`＋`go.mod`で、`DeployFunction`は`runtime=go`のinlineを許可する。Frameworkに依存するGoをinlineで送ると`go.sum`が無くビルドが失敗するので、その場合はgitを使う。編集UIはファイルの一覧（追加・名前変更・削除）とタブ。雛形（Node.js: `index.js`＋`package.json`、Python: `main.py`＋`requirements.txt`）は`entry_point`の既定とともにConsoleが持ち、サーバーは持たない。
8. **CLI/SDK/MCPにも出す。** `minerva functions deploy --source-dir <dir>`（ディレクトリ以下の通常ファイルを読み、上限を超えたらエラー）。同じ`DeployFunction`なので別経路は作らない。
9. **監査と通知。** デプロイの監査イベントには、`source_type`と、inlineならファイル数・合計バイト数・全ファイル（パス順）のパスと内容のSHA-256から作る1つのダイジェストを記録し、本文は入れない（メタデータの各フィールドは256バイトで切るため、ファイルごとの一覧は入れない）。`function.deployed`・`function.failed`の通知は変えない。

## Alternatives Considered

### Alternative 1: ソースをtarballにしてStorage Serviceのシステムバケットに置く（ADR-0092）
- **Pros**: 大きなソース・バイナリも扱える。Build CRDが小さく保てる。
- **Cons**: Build Podにpresigned取得かSTS資格情報の経路を足す必要があり、tarballの実装そのものが未着手。dev環境でSeaweedFSが必須になり、編集の保存がStorage障害に依存する。
- **Why not**: 64 KiBまでの関数にはStorageへの依存が過大。必要になったらtarball対応を別ADRで足す（`inline`と共存できる）。

### Alternative 2: ソースをFunction専用のDBテーブルやFunctionのCRD `spec`に持つ
- **Pros**: 「現在の編集中ソース」を1か所で持てる。
- **Cons**: 状態の正をCRDにする方針（ADR-0003・ADR-0082）から外れる。Versionとソースの対応が崩れ、ロールバックでコードが戻らない。
- **Why not**: 不変なBuildにソースを残すだけで、Versionとの対応が自然に保てる。

### Alternative 3: ビルドせず、実行時にソースを読み込むランタイム（Cloudflare Workers型）
- **Pros**: 保存から反映までが一瞬。
- **Cons**: Knativeのイメージ不変モデル（ADR-0108・ADR-0109）と合わない。ランタイムごとに起動時ロード機構が要り、Goは対応できない。依存パッケージの解決も自前になる。
- **Why not**: 影響範囲が大きい。ビルド待ちが問題になれば、将来の高速経路として別ADRで検討する。

### Alternative 4: 公開`TriggerBuild`でも`inline`を許可する
- **Pros**: 一貫している。
- **Cons**: Applicationからの需要が無く、ConfigMapを作る攻撃面とBuildの検証パターンが増える。
- **Why not**: 必要になった時点で外せる。

## Consequences

### Positive
- コンソールでコードを書き、保存すれば既存の`DeployReconciler`のパスでデプロイされる。新しい実行基盤は要らない。
- Version履歴からそのVersionのコードを見られる。ロールバックでコードも戻る。
- Storage Serviceに依存せず、dev環境でも動く。
- CLI・SDK・MCPが同じ入口を使う。

### Negative
- Buildの`spec`に最大64 KiBが載る。ADR-0083の保持数が多い環境でetcdの使用量が増える（実測値3.3KB/objが数十KBになりうる。保持数との積で見積もる）。
- テキストのみ。`node_modules`の同梱やバイナリファイルは扱えない。依存はビルド時にbuildpackが解決する。
- 保存のたびにビルドが走り（数分）、試行錯誤の速度はLambdaのインラインエディタより遅い。

### Risks
- **ビルド時のパッケージ取得**: Build PodのNetworkPolicy下でのパッケージレジストリへのegressが未確認（`function-design.md`の未決定事項）。本番のNetworkPolicy方針が決まるまで、`package.json`・`requirements.txt`・`go.mod`の依存解決が失敗しうる。依存なしの関数から先に確認する。
- **Versionが参照するBuildのGC**: 設計書（3.3節）はADR-0083の保持対象に含めているが、実装での確認が要る。消えるとソースが復元できない。RED→GREENのテストで固定する。
- **ソースへの秘密の混入**: 本文は監査に入れないが、Buildの`spec`とConfigMap（Secretでない）に平文で残る。秘密は`config_ref`で渡す旨を警告として出す。
- **エディタのXSS**: 保存したコードを描画する際は常にテキスト（CodeMirrorのドキュメント）として扱い、HTMLとして解釈しない。
- **巨大ファイル・パス攻撃**: 検証は二段（サーバー・CEL）で、境界値と不正パスをテーブル駆動テストで網羅する。
- **実機未確認**: gVisor上での`materialize`（`cp -L`でConfigMap volumeのシンボリックリンクをたどる）と、ビルド側が`go.sum`を解決できるかは、実クラスタで確認する。Podの仕様そのものは実kube-apiserver（envtest）で受理されることを確認済み。
- **GoはFramework非依存に限る**: inlineのGoは`go.sum`を持てない（64 KiB上限）ため、外部モジュールに依存するGoはgitを使う。

## Related

- [ADR-0003](0003-crd-based-state-management.md)
- [ADR-0082](0082-crd-source-of-truth-operations-backup-versioning-list-orphans.md)
- [ADR-0083](0083-release-build-retention-gc-and-build-limits.md)
- [ADR-0084](0084-git-source-credentials-webhook-autobuild-and-registry-build-cache.md)
- [ADR-0092](0092-system-buckets-created-via-storage-platform-rpc-namespaced-by-caller.md)
- [ADR-0102](0102-provisioning-progress-ui-uses-get-as-truth-and-notifications-as-refetch-signal.md)
- [ADR-0109](0109-function-model-immutable-versions-http-contract-and-limits.md)
- [ADR-0113](0113-function-invoke-rpc-calls-public-endpoint-with-forwarded-caller-token.md)
- [function-design.md](../design/function-design.md)
- [function-implementation-todo.md](../todo/function-implementation-todo.md)
