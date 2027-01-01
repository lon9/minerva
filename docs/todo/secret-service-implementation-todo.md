# Secret Service 実装TODO

設計は[secret-service-design.md](../design/secret-service-design.md)、決定は[ADR-0153](../adr/0153-secret-service-postgres-secretbox-versioned-secrets-read-via-workload-identity.md)。

進め方: 各Phaseは先にテストを書く（RED）。各RPCは**認可拒否のテストを最初に**書く。互換性維持は不要（pre-release）。Postgresと`pkg/secretbox`の使い方は`services/ai`・`cmd/ai-admin`、サービスの骨組み（認可・監査・ServiceOperator・chart・dev配線）は直近の`kv`を雛形にする。

状態（2026-12-09）: 実装、Dockerを使うテスト、visualの基準画像、Kindでの実機確認（ワークロードからの読み出し、SDK 3言語、監査、Project削除の連動、鍵のローテーション、サンプル）と実測は完了し、ADR-0153はaccepted。

## Phase 1: `pkg/secretbox`のAAD補助関数

- [x] 長さ付きでAADを組み立てる関数のテスト（区切りを含む部品で衝突しないこと、部品の順序・個数が違えば別の列）→ 実装
- [x] IAM（`repo.IdentityProviderSecretAAD`）・AI・Notification（`aadFor`）を同じ関数に寄せる。既存の暗号文は移行しない。dev/Kindで再登録が要る旨を各RUNBOOKに書く

## Phase 2: DBと`services/secret`の管理系

- [x] `db/secret`（マイグレーション: `secrets`・`secret_versions`・`secret_key_usage`、状態と暗号文のCHECK制約、`(project_id, name)`の一意制約）と`db/secret/dbtest`
- [x] `db/secretrepo`（testcontainers）: 版の採番が並行追加で重複しない、上限の確認が並行作成で超えない、削除済みの名前は再利用できない、他Projectの`secret_id`は引けない
- [x] `proto/paas/secret/v1/secret.proto`、`buf generate`。SDKラッパーを作るまでは`sdk/testdata/rpc-coverage.json`の除外に理由付きで載せる
- [x] `services/secret/permissions.go`（設計書4章の表）と事前定義ロール`secret.accessor`。テストで、`secret.versions.access`がadmin tierで、scout・tacticianに入らないことを固定する
- [x] 全RPCの認可拒否テスト（`guard_coverage_test.go`を含む）→ ガード。IAM Authzに届かない時も拒否する
- [x] `Create`/`Get`/`List`/`Update`/`Delete`/`Restore`、`AddSecretVersion`/`ListSecretVersions`/`Enable`/`Disable`/`Destroy`。状態遷移・上限・入力検証のテーブル駆動テスト
- [x] 版の追加で、暗号化と`secret_key_usage`の加算が同じトランザクションになること

## Phase 3: `AccessSecretVersion`と漏えい対策

- [x] 認可拒否（reader・writerが拒否される）のテストを最初に書く
- [x] `latest`の解決（`ENABLED`の最大版）、無効・破棄・削除済みの扱い
- [x] 値の型にログ出力を塞ぐラッパー。番兵値を保存・読み出し・失敗させ、ログ・トレース属性・エラーメッセージ・監査イベントのどこにも現れないことをテストする
- [x] `Cache-Control: no-store`、Connect GETを受けないこと
- [x] 主体ごとのレート制限（トークンバケット。`pkg/keyedlimit`は同時実行数用で使えない）
- [x] 暗号文を別の版・別のSecretの行へコピーすると復号に失敗すること（`db/secretrepo`）
- [x] `security-reviewer`のレビュー（設計書9章の脅威モデルと突き合わせる）（2026-12-08。CRITICAL・HIGHなし。MEDIUM 2件・LOW 4件はすべて修正）

## Phase 4: `secret-admin`と運用系

- [x] `cmd/secret-admin`（設定・鍵の解決に失敗したら起動しない・migrate・:8130/:8131）
- [x] `ServiceOperatorService`（`DescribeCatalog`、`OPT_IN`、`handles_project_deletion: true`）。`OnProjectDeleted`は猶予なしで全行を消し、冪等
- [x] 猶予を過ぎた削除済みSecretのパージ（複数レプリカで同時に走っても安全な`DELETE`。`delete_time`の部分インデックスを張り、件数を区切って消す。`OnProjectDeleted`も同じく区切る）
- [x] 監査のrecorder配線（設計書8章）。audit-writer側の`source_service`の登録（完全一致）を確認する
- [x] `secret-admin rotate-secret-key`（分割して読む。再暗号化も新しい鍵の`secret_key_usage`に数える）と、`secret_key_usage`のメトリクス・4,000万回の警告
- [x] dev配線: Procfile/Makefile（`make dev FEATURES=secret`）・`.air/secret-admin.toml`・`dev-bootstrap.sh`（trusted system service登録と`init-catalog`）・`.env.example`（`sync-env-example`スキル）・Traefikのローカルルーター
- [x] e2e（実Postgres＋実IAM Authz。`e2e/secret_lifecycle_test.go`）: 有効化→作成→版の追加→読み出し→無効化で1つ前に戻る→破棄→削除→復元→Project削除で全行が消える
- [x] e2e: Workload Identity。`secret.accessor`のない紐付けは拒否、付与後は読める。拒否と成功が監査に残る（認可と監査の組み合わせは`e2e/secret_lifecycle_test.go`、実トークン交換はKindの`e2e/devcluster/secret_test.go`）

## Phase 5: SDK / CLI / MCP / Console / docs

SDKは`sdk/go`・`sdk/typescript`・`sdk/python`を同じコミットで更新する（`docs/CONTRIBUTING.md`）。

- [x] SDK: 1:1ラッパー、`AddSecretVersion`は自動再試行しない、メモリ上のTTLキャッシュ（既定で有効・60秒、無効化できる。ディスクに書かない。エラーはキャッシュせず、期限切れ後に取得できなければ古い値を返さずエラーにする。キーは`project_id`・名前・版の指定）。挙動を`docs/design/sdk-common-behavior.md`と`sdk/testdata/`に固定し、除外を外す
- [x] Workload Identityの認証で、アプリ・Function・Jobから3言語で読めること（テナントPodからゲートウェイへの到達を含む）。2026-12-09にKindで確認。Pod内はSDKを使わないHTTP呼び出し（SDKは未公開）、3言語のSDKはPodと同じ主体のトークンでホストから読む（`e2e/devcluster/secret_test.go`、`sdk/{typescript,python}`のKindテスト）
- [x] CLI `minerva secrets`: 値は`--data-file`（`-`はstdin）だけで受ける。`access`は値だけをstdoutに出す。`destroy`・`delete`は確認あり
- [x] MCP: メタデータ系だけをツールにし、`delete`・`destroy`・`disable`は`destructive`＋`confirm_field`。**`AccessSecretVersion`と`AddSecretVersion`が登録されないことをテストで固定する**（`(paas.mcp.v1.tool)`を付けなければ登録されない）
- [x] Web Console: 一覧・作成・版の追加（入力は送信後に消す）・無効化・破棄・削除と復元。値は「コピー」を押したときだけ読み、stateとDOMに残さない。`scoped-id.ts`に接頭辞を足す。モックUIテストとvisualの更新
- [x] Traefik（ローカル・本番の`routers.yml`）とvite proxy
- [x] docs-portal（`make docs`）と利用者ガイド（ローテーションの順序、権限がProject単位であること、`secret.accessor`の付与、`iam.serviceaccount.admin`の保持者も読めること）

## Phase 6: Configからの参照

解決はConfigRevisionの作成時に、呼び出し元のトークンで行う（2026-12-07決定、設計書7章）。

- [x] `ConfigRevisionSpec.secretRefs`と`config.proto`（`version`必須、環境変数名は`data`・`databaseRefs`・`kvRefs`と重複不可）、`make generate-crds`
- [x] `secret.versions.access`を持たない主体の`secretRefs`が拒否されるテストを最初に書く
- [x] config-adminが呼び出し元のトークンを転送して`AccessSecretVersion`を呼び、K8s Secretへ展開する。1つでも失敗したら何も作らない（fail-closed）。監査が呼び出し元の名義になることもテストする（呼び出し元の名義になることは2026-12-09にKindで確認）
- [x] ConfigのSOFT依存に`secret`を宣言
- [x] インラインの`secrets`を廃止: proto・CRD・config-admin・CLI・SDK 3言語・Console・宣言的apply・docs
- [x] `minerva-samples`を更新し、Secretのサンプルを足す（`applications/secret`とplayground。[minerva-samples#6](https://github.com/lon9/minerva-samples/pull/6)。本リポジトリの`feat/secret-service`の後にマージする。2026-12-09にKindで、Dockerfileでビルドしたバイナリを実Pod上で動かし、READMEの手順で版の切り替えまで確認。プラットフォーム上のGitビルドは非公開リポジトリの認証情報が要るため未確認）
- [x] ADR-0078に、インラインSecretを廃止したことを追記する

## Phase 7: Helm・本番展開

- [x] `deploy/helm/secret-admin`（Kubernetes APIの権限なし、NetworkPolicy、鍵のSecretは`secret-admin`だけがマウント）、`ServiceOperatorService`の内部ルーター、chartのテスト
- [x] Kindスタックへの組み込み（`releases.tsv`・stack-values・`bootstrap.sh`・`mk/image.mk`・audit-network-policies）と実機確認（2026-12-09）
- [x] RUNBOOK: 鍵の生成・保管・ローテーション・喪失時の影響、DB復元（[ADR-0137](../adr/0137-per-store-rpo-rto-and-backup-destinations.md)の表に追加）、漏えい時の手順
- [x] レート制限の初期値と監査イベント量の実測（設計書10章。初期値は変えない）
- [x] [control-plane-architecture.md](../architecture/control-plane-architecture.md)にサービスを追記し、ADR-0153をacceptedにする

## 決定済みの追加

- [x] 宣言的applyの`kind: Secret`（メタデータだけ。plan／apply／prune／export）

## 対象外（ADR-0153 Decision 11ほか）

Transit、動的Secret、Podへのマウント・sidecar、外部KMS、自動ローテーションのスケジュール、Secret単位・Environment単位の権限。
