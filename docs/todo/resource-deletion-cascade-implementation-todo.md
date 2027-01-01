# リソース削除時の関連リソース後始末 実装TODO

リソースを削除したとき、関連リソースが残らないようにするための作業一覧。2026-10-07に削除系RPC（17個）と[ADR-0068](../adr/0068-environment-deletion-via-hook-with-grace-period-bucket-purge.md)・[ADR-0074](../adr/0074-project-lifecycle-soft-delete-and-async-cascade.md)を突き合わせて洗い出した。

方針: minervaは未リリースなので、スキーマ・proto・CRDは互換性を気にせず直接変更する（AGENTS.md「Compatibility policy」）。各項目はTDD（RED→GREEN）で進め、完了時に本ファイルのチェックを更新する。

## 現状（対応済みの確認）

- [x] Project削除: storage / registry / audit / notification / iam が`OnProjectDeleted`を実装済み（ADR-0074のカスケード）
- [x] Environment削除: `OnEnvironmentDeleted`→Environment CRD削除→finalizerでNamespace削除（ADR-0068）
- [x] Bucket削除: finalizerでSeaweedFS側をパージ
- [x] Application / Job削除: ownerReferenceでK8sのGCが生成物を削除。Applicationはクォータ返却とwebhook Secret削除も実施
- [x] Group削除: `group_members`を両方向（所属行・メンバーとしての行）で削除
- [x] Project削除時のIAM: SAを1件ずつ削除（Hydra client含む）→RoleBinding / Group / CustomRole / AccessRequestを一括削除→L2キャッシュ無効化

## Phase 1: 高優先度（実害あり）

- [x] **#1 Project削除でEnvironment CRD・Namespace・ワークロードが残る** **（2026-10-07完了）**
  - 実装: `services/application/project_deleter.go`の`ProjectEnvironmentDeleter`が、全クラスタ（`WithProjectClusters`）のEnvironment CRDから`Spec.ProjectID`が一致するものを列挙し、既存の`EnvironmentDeleter`で削除する（クォータ返却も共通）。見つけた件数を返し、Namespaceが消えるまで（Terminating中も数える）`OnProjectDeleted`は`IN_PROGRESS`、0件で`DONE`、失敗は`FAILED(reason)`。`cmd/application-admin`で配線
  - lifecycle: `handles_project_deletion=true`。registry・storageへの`SOFT`依存を追加し、Applicationが先の段になるようにした（Namespaceと一緒に消えるBuildのfinalizerがレジストリのタグを消すため、#6aの前提でもある）。`SOFT`は削除順だけに効き、自動有効化や無効化のブロックには効かない
  - 確認済み: `MarkDeleted`は`state='DELETED'`にするだけでProject行を消さない（`db/projectrepo/project_repository.go`）。Environment CRDはspecにしかprojectを持たないため（ラベルなし）、一覧→絞り込みにした。DBの`environments`行には依存しないので、行の有無に左右されない
  - 未確認: 実クラスタでの結合（Phase 4のe2eで確認する）
- [x] **#2 ServiceAccount削除でHydraのJWT Bearer grantが失効されない** **（2026-10-07完了）**
  - 実装: `BindingService.DeleteByServiceAccount`（各bindingを`Delete`と同じ順序＝grant失効→行削除で消し、最初の失敗で止めて再試行可能にする）。`ServiceAccountService.Delete`が`WithBindingRevoker`で受け取り、Hydra clientの削除より前に呼ぶ。`ProjectDeletionService`は同じインスタンスを共有するので、Project削除経路にも効く。`cmd/iam-admin`は`newBindingRevoker`で、workload identity有効時のみ配線する（`ApplicationPlatformAddr`には依存しない。それはbinding RPCの有効化だけを決める）
  - 検証: 実Hydraのe2e（`TestJWTBearerGrant_RealHydraResolvesTheBoundServiceAccount`の追加サブテスト）でSA削除後にgrantが404になりトークン交換が拒否されることを確認。revokerを外す変異では「grantが200のまま残る」で失敗することも確認済み
  - 残り: workload identityが無効な構成でbindingが残っていた場合（過去に有効だった等）は失効されない。bindingは有効化時にしか作れないため現状は許容

## Phase 2: 中優先度（孤立データ）

- [x] **#3 ServiceAccount個別削除でRoleBinding・group_membersが孤立する** **（2026-10-07完了）**
  - 実装: `ServiceAccountRepository.Delete`が、データ変更CTEで`role_bindings`・`group_members`の該当行とSA行を1文で削除する（原子的）。`ServiceAccountService.Delete`が行削除の後に`WithProjectCacheInvalidation`で該当ProjectのL2キャッシュを無効化する。無効化の失敗は、SAが既に消えていても`RoleBindingService`と同じ方針でエラーとして返す（古いエントリが権限を与え続けるため）
  - 検証: 実Postgresで、削除したSAの行だけが消え別SAの行が残ることを確認（`db/repo`）。順序と失敗時の挙動は単体テスト（`services/iam/admin`）
  - 未確認: Userの削除や`RemoveMember`系で同じ穴がないか、`project_access_requests.requester_principal_type='service_account'`の行（承認待ちが孤立しうる）はまだ見ていない。#6cで合わせて確認する
- [x] **#4 Environment削除でApplicationのwebhook Secretが孤立する** **（2026-10-07完了）**
  - 現状: webhook SecretはNamespaceの外にあるため、Namespace削除では消えない。`DeleteApplication`は消すが`EnvironmentDeleter`は消さない
  - 対応: `EnvironmentDeleter`が、Environment内の全Applicationのwebhook Secretを削除する（クォータ返却と同じ列挙を共用）。失敗はクォータ返却と同様にログして続行するか、リトライさせるかを決める（孤立Secretは漏れとして残るため、リトライ寄りが望ましい）
  - 実装: `EnvironmentDeleter`が`WithEnvironmentWebhookSecrets`で受け取り、CRD削除の**前**に、Environment内の全Applicationのwebhook Secretを削除する（Application一覧はクォータ返却と共用）。失敗はエラーで返してCRDを残し、Project Serviceにリトライさせる（CRDが消えるとApplicationを列挙できず孤立が確定するため）。`ProjectEnvironmentDeleter`は同じ`EnvironmentDeleter`を使うのでProject削除経路にも効く。`cmd/application-admin`はwebhook有効時のみ配線
  - 参照: `services/application/environment_deleter.go`、`services/application/application_service.go`

## Phase 3: 調査（漏れかどうか未確定）

- [x] **#5 Application削除時のWorkloadIdentityBinding** **（2026-10-07調査完了・対応不要）**
  - Applicationに紐づくbindingが、アプリ削除後も残るか。残るなら、削除フックでIAM側のbindingを削除する（Application → IAMの呼び出しになるため依存方向も確認する）
  - 結論: bindingは残るが無害なので、Application → IAMの削除フックは足さない。subjectは`system:serviceaccount:<env namespace>:<application id>`で、Application IDはランダム生成（再利用されない）ため、残ったbindingに一致するトークンは二度と発行されない。bindingの寿命はServiceAccountに従属し、SA削除（#2）・Project削除で失効される。フックを足すとApplication → IAMの依存が増えるだけで得るものが小さい
  - 参照: `services/iam/admin/application_ownership_client.go`、`services/iam/admin/connect_workload_identity_binding.go`
- [x] **#6a `applicationRef`なしのBuild**が押したレジストリのタグ **（2026-10-07調査完了・対応不要）**
  - Environment削除: Namespaceと一緒にBuild CRが消え、finalizer（build-controller）がタグとログを消してから解放する。controllerが止まっている間はNamespaceが`Terminating`のまま待つだけでタグは漏れない（復帰すれば進む）。後始末が5分失敗し続けた場合のみfinalizerを外して`paas_build_cleanup_leaked_total`を数える（ADR-0083で許容済みの漏れ）
  - Project削除: Application ServiceがRegistryより前の段（#1のSOFT依存）でEnvironmentを消し、そのあとRegistryの`PurgeProject`が全タグを回収するため、finalizerが漏らしたタグも残らない
  - 参照: `services/build/build_finalizer.go`、`services/registry/project_deletion.go`
- [x] **#6b Release / Config サービスの`OnProjectDeleted`未実装** **（2026-10-07調査完了・対応不要）**
  - ReleaseのCRD、ConfigRevisionのCRDとそのSecretは、いずれもEnvironmentのNamespace内にあり、Environment削除（#1でProject削除からも呼ばれる）のNamespace削除で消える。Namespaceの外に置くオブジェクトはwebhook Secretだけで、#4で対応済み
- [x] **#6c 他の削除系RPC** **（2026-10-07調査完了・2件修正）**
  - `DeleteGroup`: そのGroupをprincipalとする`role_bindings`が残る（principal_idは多態でFKなし）→ 修正。`GroupRepository.Delete`が`group_members`と同じ並びで該当bindingも消す。キャッシュ無効化は削除前に解決する`AffectedProjectIDs`が既にbinding側のProjectを含むため追加不要
  - `DeleteCustomRole`: 参照中のbindingがあるとFK違反が生のエラーでInternalになっていた → 修正。`repo.ErrRoleInUse`を新設し`FailedPrecondition`に写像（データはFKが守っていた）
  - 問題なし: `DeleteRoleBinding`・`RemoveMember`（どちらもL2キャッシュ無効化済み）、`RevokeTrustedSystemService`（行削除→Hydra clientのingest audience除去。発行済みトークンは有効期限まで生きるがコメントで明記済み。信頼判定はキャッシュを持たずDBを引く）、`RevokeOperator`（行削除のみ。最後の1人は拒否）、`DeleteConfigRevision`（Secretを併せて削除）、`DeleteJob`（ownerReference）、`DeleteRepository`・`DeleteTag`（zot側のタグを削除）
  - `project_access_requests`: 申請者にServiceAccountを置く経路は現状なく（設計書10.5、Phase 1は`user`のみ）、SA個別削除で承認待ちが孤立することはない。SAが申請できるようにする変更を入れる時は削除時の扱いも決める
  - Organization削除はRPCがなく対象外。将来足す時はProject削除（ADR-0074）と同じカスケードを通す

## Phase 4: 検証

- [~] Project削除のe2e: **一部完了（2026-10-07）**。`e2e/project_deletion_cascade_test.go`（依存順・IAM最後・失敗保持・復元、IAM/通知/監査は実Postgres）と`TestProjectDeletionCascade_ApplicationServiceReclaimsEveryEnvironmentOfTheProject`（実kube-apiserver＋実クォータ表で全Environmentを回収し他Projectは無傷）。**残り**: Storage（SeaweedFS）・Registry（zot）・Hydraを含む1本通しは、実SeaweedFS/zotをe2eで立てる基盤がなく未実施。各サービスの`OnProjectDeleted`単体と`e2e/build_tag_cleanup_registry_test.go`等で個別には確認済み
- [x] Environment単独削除のe2e: Namespace・webhook Secret・クォータが回収され、兄弟Environmentが無傷であることを確認する **（2026-10-07完了）** `e2e/environment_deletion_cascade_test.go`（実kube-apiserver＋実Postgresのクォータ表。webhook Secretの配線を外す変異で失敗することを確認済み）。レジストリタグはBuild finalizerの責務で`e2e/build_tag_cleanup_registry_test.go`が確認する
- [x] ServiceAccount単独削除のe2e: Hydra clientとgrant、role_bindings、group_membersが消え、削除したSAのトークンで認可が通らないことを確認する **（2026-10-07完了）** `e2e/service_account_deletion_cascade_test.go`（Hydra client・role_bindings・group_members）と`e2e/workload_identity_jwt_bearer_test.go`（JWT Bearer grant）
- [x] 完了後、ADR-0074（Decision 8を追記）とapplication-executionの設計書を実装に合わせて更新する **（2026-10-07完了）**

---

## レビュー由来の項目（2026-11-17 追加）

Product Experience ReviewとWeb Consoleのデザインレビューから、本書の範囲に当たる項目。正本は [`docs/todo/review-followup-implementation-todo.md`](review-followup-implementation-todo.md) で、状態はそちらで管理する。ここは索引で、本書の既存の項目は変更していない。

- **OPS-11** Project削除の停止を知らせるアラートを足す
- **DOC-07** RUNBOOKに「Project削除が進まない」の節を足す
- **IMP-43** 状態の共通形を実装する（要約、理由、削除中Projectの理由）
