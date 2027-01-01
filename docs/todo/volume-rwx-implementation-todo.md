# Volume 実装TODO（段階2: RWX、Workspaceへのマウント）

決定は[ADR-0176](../adr/0176-volumes-are-environment-resources-owned-by-tasks-and-mounted-into-applications-and-workspaces.md)（accepted）の決定2・4〜8。段階1（RWO、Application単独）は[volume-implementation-todo.md](./volume-implementation-todo.md)。前提のスパイクは[結果](../spikes/volume-rwx-spike-results.md)（条件付き）。

進め方: 各Phaseは先にテストを書く（RED）。RPCは**認可拒否のテストを最初に**書く。互換性維持は不要（pre-release）。段階1の`VolumeService`・Reconciler・Quota・manifestを拡張し、作り直さない。

状態（2026-12-19）: Phase 0〜4完了（コード側）。Phase 3の「NetworkPolicy・Pod Security」はKindで確認済み。Phase 5（基盤の確認）は、Longhorn RWXをVultrで測定済み（2026-12-19）。測定と文書化まで完了。本番で有効にする判断だけが運用者に残る。

## 方針（2026-12-19）

- **開発にクラスタ基盤は要らない。** minervaは特定の基盤を前提にしない（ADR-0176の決定8）。Phase 1〜4は、envtest・fake・Kind（NFSサーバーPodの静的PV）で進める。
- **基盤は「有効にする条件」として扱う。** RWXは、プラットフォームの設定で容量制限つきのRWX StorageClassを宣言した時だけ有効にする（既定は無効）。Kindの普通のNFSは容量を制限できないので、devでは検証用の設定で有効にする。本番の有効化はPhase 5の合格が条件。
- **本番の基盤は未定。** 既存の共有ストレージ（NAS・SAN・Ceph）は無い前提（オンプレミス）。第一候補はLonghorn RWX、代案は専用ノードのZFS＋NFS（`democratic-csi`）。Rook-CephFSはADR-0061の理由で選ばない。VultrのVFSは自前k3sで使えるか、容量制限が効くか、公式情報に無く、VirtioFSでもあるので見送る（Vultrは検証環境で、本番ではない）。
- **基盤への要求（Phase 5で確かめる）:** RWXのPVCが作れる／PVCの`storage`が上限として効く／書き込みの可視性が数十ms／拡張できる。

## Phase 0: 着手前に決めること

決定済み（2026-12-19、ユーザー確認）:

- [x] 設定名は`PLATFORM_VOLUME_RWX_STORAGE_CLASS`（`Config.VolumeRWXStorageClass`）。空なら無効。容量の既定・上限・Environment合計はRWOと同じ枠（別枠にしない）。基盤の最小容量は基盤ごとに調べる（Phase 5）
- [x] `access_mode`は`CreateVolumeRequest`に足し、作成後は不変（RWO↔RWXは認めない）
- [x] **ApplicationもRWXをマウントできる。レプリカ1の制約は外さない。** オーケストレータのApplicationがcloneしたリポジトリをWorkspaceと共有する筋書き（ADR-0176の背景2、agent-platform-design 5.1）に要るため。複数レプリカでの共有は対象外のまま
- [x] Workspaceの`subPath`は`tasks/<task_id>`（`task_id`の無いWorkspaceは`workspaces/<workspace_id>`）。サーバーが組み立て、利用者は指定できない
- [x] 共有の読み取り領域はVolume内の固定パス`shared/`を`readOnly`でマウントする

## Phase 1: `Volume` CRDとReconciler

- [x] `VolumeSpec`に`accessMode`（`ReadWriteOnce`/`ReadWriteMany`、不変）を足す。CELで不変を検証。`make generate-crds`。`volume_crd_test.go`
- [x] `VolumeReconciler`: `accessMode`に応じてPVCのaccessModesとStorageClassを選ぶ。RWXの設定が無効なら、`Failed`ではなく、`Pending`の理由`RWXNotEnabled`で止める。純関数のテーブル駆動テスト
- [x] RWXのPVCの拡張: 基盤が拡張に対応しない場合の`ResizeFailed`は段階1と同じ
- [x] Quotaの加算（`environment_volume_quota.go`）がRWXでも同じに数えられること
- [x] `volume_envtest_test.go`にRWXのケースを足す

## Phase 2: API（Application Service）

- [x] `volume.proto`: `access_mode`（enum、`CreateVolumeRequest`と`Volume`）。MCPの`description`に、**Workspaceをまたぐファイルロックは効かない**ことを英語で書いた。`buf generate`済み。Workspaceへのマウントの指定は`workspace.proto`側で、Workspaceの作成と一緒に行う（下の項目）
- [x] 権限キーは`workspace.workspaces.mountVolume`（ユーザー決定、2026-12-19。検査するのはWorkspace Serviceなので、`useInternet`と同じ形でWorkspace側が宣言する。admin、OperatorRoleには含めない）。`CreateWorkspace`が`volumes`付きの時だけ`create`に加えて検査する（拒否のテスト済み）
- [x] 認可拒否のテスト→ `CheckPermission`ガード。新しいRPCは無く、`access_mode`を通す`CreateVolume`は既存の`application.volumes.write`のガードと拒否のテストでカバーされる（`TestEveryVolumeRPCReachesTheAuthorisationGuard`）。`mount-workspace`のガードは上の項目と同時
- [x] `CreateVolume`: RWXの設定が無効なら`FAILED_PRECONDITION`（`ErrRWXNotEnabled`）。application-adminは同じ`PLATFORM_VOLUME_RWX_STORAGE_CLASS`が空でないかで判定する（`VolumeRWXEnabled`）。容量の範囲はRWOと同じ枠で検証済み。`access_mode`は作成後に変更できない（`UpdateVolume`の更新対象外）
- [x] `task_id`による所有（ADR-0176の決定4）: `CreateVolumeRequest.task_id`、ラベル`paas.dev/task-id`。作成の前後に`CheckTaskOpen`（`WithVolumeTaskChecker`）、指定には`application.volumes.delete`も要る。Taskが閉じると`OnTaskClosed`→`VolumeService.PurgeTask`（全クラスタ）が削除し、削除保護・マウント中のVolumeは`TaskRefusal`で理由を示して残す。`project`の`TaskServicesAfterEnvironments`に`application`を追加
- [x] Workspaceの作成でVolumeを指定する検証: `CreateWorkspaceRequest.volumes`（`volume_id`・`mount_path`・任意の`shared_mount_path`）と`task_id`。同じEnvironment・同じProject・RWX・削除中でないこと、パスの形（`..`・`/etc`等・重複・`/workspace`）、`task_id`はUUID。`subPath`はサーバーが`tasks/<task_id>`か`workspaces/<workspace_id>`と`shared`（`readOnly`）で組み立てる。`task_id`はパスの名前だけで、Taskの所有ではない（ユーザー決定）。**`task_id`を他のTaskのものにすれば、そのTaskの作業領域が見える**ので、`mountVolume`はadminの段に置いてある
- [x] 監査ログ: Workspaceの作成イベントのmetadataに`volumes`を足した。クォータ: 追加なし（Volume自体が加算済み）

## Phase 3: Workspaceへのマウント

- [x] （orchestratorの`buildWorkspacePod`、`WorkspaceSpec.volumes`、CEL）`services/workspace`のPod生成に`volumes`・`volumeMounts`を足す。`subPath`は`task_id`から組み立て、`..`を拒否する。読み取り専用の領域は`readOnly: true`。gVisor・非root・`fsGroup`は段階1のスパイクと同じ設定。純関数のテスト
- [x] 他のWorkspaceのパスがマウントの範囲に含まれないこと: CRDが`..`と絶対パスの`subPath`を拒否（envtest）、サーバーは`subPath`を組み立てる
- [x] NetworkPolicy・Pod Security（`require-restricted-pod-security`）が`persistentVolumeClaim`を許すこと（段階1で確認済み。Workspace用のNamespaceでも確かめる。2026-12-19 Kindで確認: 実クラスタのVAP `require-restricted-pod-security`は`persistentVolumeClaim`を許す型に含め、gVisor・非root・`subPath`・`readOnly`付きでPVCをマウントするPodがenvのNamespaceでadmission（server dry-run）を通った。対照の`hostPath`は拒否された。NetworkPolicyはkubeletのマウントに関与しない）
- [x] Workspaceが残る間の使用中の検査（`volumeUsers`がWorkspaceも数える。`application-admin`にworkspacesのget/list、`workspace-admin`にvolumesのgetのRBACを追加）。Workspaceの削除でVolumeが残るのは、PVCがWorkspaceの所有でないため（Pod生成のテストで確認）。実クラスタでの確認は下のPhase 3の通し確認（Kind）で済み。基盤の性質（容量・拡張）はPhase 5

- [x] **Kindでの通し確認（2026-12-19）**: NFSサーバーPod＋静的PV（StorageClass `rwx-nfs-dev`、`PLATFORM_VOLUME_RWX_STORAGE_CLASS`は`kubectl set env`で一時的に設定。Kindのチャートにはこの設定の渡し口が無かった。下の「ローカルでRWXを使う」で`DEV_RWX_NFS=1`にした）。CLIで`volumes create --access-mode rwx`→PVCがBound→gVisorのWorkspace2つが同じ`--task-id`で`/work`を共有し、片方の書き込み・追記がもう片方に見える。`/shared`は`ro`で書けない。別の`task-id`のWorkspaceからは見えない。Volumeはマウント中の削除が`STATE_CONFLICT`（マウントしているWorkspaceを列挙）で拒否され、Workspaceを全部消しても残り、同じ`task-id`の新しいWorkspaceから同じデータが読める。RWOのVolumeのマウント・`/etc`へのマウント・存在しない名前は拒否。権限`workspace.workspaces.mountVolume`はカタログ取り込み（`init-catalog`）後に効く（無い間は拒否される）。`df`は1007G（普通のNFSは容量を制限できない。スパイク結果どおり）。**Task所有のVolumeの削除もKindで確認**（RWOで。経路はアクセスモードに依らない）: Taskを閉じると、削除保護なしの所有Volumeは消え、Task所有でないVolumeは残る。削除保護ありのVolumeは残り、Taskは`Deleting`で理由`DeletionBlocked`にVolume名を示す。保護を外すと次の掃引でVolumeが消え、Taskは`Closed`になる。この確認で、**project-adminの`CheckTaskOpen`の許可表に`application`が無く、`--task`付きの`CreateVolume`が常に`INTERNAL`になる不具合**を見つけて直した（`platform_binding.go`）。CLIにも`volumes create --task`を足した。**RWX無効時もKindで確認（2026-12-19）**: `application-admin`から`PLATFORM_VOLUME_RWX_STORAGE_CLASS`を外すと、`volumes create --access-mode rwx`は`failedprecondition: ReadWriteMany volumes are not enabled on this platform`で拒否され、同じ条件のRWOは作れる（対照。確認後に削除し、設定は戻した）

## Phase 4: CLI・SDK・MCP・Console

手順は`docs/CONTRIBUTING.md`の「Changing the API: keep every SDK in step」。protoの変更と同じコミットで3言語（`sdk/go`、`sdk/typescript`、`sdk/python`）を直す。

- [x] 3言語のSDKラッパー（`access_mode`）: ラッパーはprotoの型をそのまま通す1:1なので、`buf generate`済みの生成物で`accessMode`・`WorkspaceVolume`・`task_id`が通る。ラッパーの変更は不要
- [x] CLI: `minerva volumes create --access-mode rwo|rwx`（一覧に`ACCESS`列）、`minerva workspaces create --volume <名前かid>:<mount>[:<shared-mount>] --task-id`（名前はVolumeのlistで解決。`subPath`は指定できない）。CLIリファレンス（generated）も再生成
- [x] Web Console: ボリューム作成の`access_mode`（共有を選ぶとファイルロックの制約を表示、ヒントにRWXが有効な基盤のみの旨）、一覧に「アクセス」列。ConsoleにWorkspaceの作成画面は無い（一覧・削除のみ）ので、マウント欄は対象外
- [x] 宣言的apply: `Volume`の`accessMode`はproto駆動の不変フィールドとして置換＋データ消失の警告になる（`plan_test.go`で確認、`describe.go`の説明を更新）。Workspaceはマニフェストの種別に無い（使い捨て）ので対象外
- [x] docs-portal: `volumes.md`にRWXの節（用途、Workspaceのマウント、ロックの制約。段階1で書いた「File locks」をRWXの有効化に合わせて更新する）。`docs/design/application-execution-design.md`の3.7を更新

## Phase 5: 基盤の確認（本番で有効にする条件）

選んだ基盤（第一候補: Longhorn RWX）で、スパイクのスクリプトを流して合否を出す。結果は[スパイク結果](../spikes/volume-rwx-spike-results.md)に追記する。**不合格なら、その基盤ではRWXを有効にしない。**

- [x] 任意のクラスタで流せるスクリプト: `scripts/volume-rwx-check.sh <storage-class> [size-mib]`（kubectlだけ。容量・可視性・`rename`/`O_EXCL`の排他・メタデータ操作の時間を測る。拡張・障害復旧・常駐の費用は含まない）。Kindのlocal-path（ACCESS_MODE=ReadWriteOnce）で動作を確認し、容量の検査が「基盤は全体を見せる」として正しく落ちることを確かめた。RWXの基盤での合否は未測定
- [x] 1回の窓で測る準備（2026-12-19、課金なし）: `deploy/infra/vultr-rwx/`（Vultrにk3s 4ノード＋Longhorn。Tofu・cloud-init・`window.sh all`・`workload-steps.sh`・README）。`tofu test`と`bash -n`、生成YAMLの解釈まで確認済み。実クラスタでは未実行（cloud-init・k3sとLonghornの版・`golang:1.27`・GitHubのclone）。`scripts/volume-rwx-check.sh`に`WRITER_NODE`/`READER_NODE`を追加（ノードをまたぐ可視性）。下の項目は`window.sh`のphaseに対応する
- [x] 容量の上限: 1つのWorkspaceがVolumeを埋めても、他のVolumeに影響しない。`df`がPVCの大きさを見せる（Longhorn RWXで合格、2026-12-19）
- [x] 可視性: gVisor同士・gVisorとruncで、作成・上書き・追記・`rename`が数十msで見える（**Longhornの既定は約30秒で不合格。StorageClassの`nfsOptions`に`actimeo=0`を付けると16〜35msで合格**。`actimeo=1`は約1秒で不合格）
- [x] 所要時間: 測定済み。**ファイル数の多い作業は桁違いに遅い**（3万ファイルのclone 15秒→970秒、`git status` 4.7秒→1849秒、`go build` 4倍）。レプリカ数は効かず、主因はNFSのメタデータ往復（[結果](../spikes/volume-rwx-spike-results.md)）。切り分けは済み、`actimeo`の中間値は未測定
- [x] Longhorn RWXの場合: share-manager再起動は約1秒・書き込み失敗0、レプリカのノードの電源断も失敗0。ディスク消費はレプリカ数に比例。`open-iscsi`は必要（cloud-initで入れた）。レプリカの再構築時間は未測定
- [x] 拡張: 1GiB→2GiB、gVisorのPodから84秒で見えた（合格）
- [x] 常駐の費用: RWXのVolumeごとにshare-managerのPodが約90〜120MiB。10 Volumeで約1GB。省リソースの基準に合うかは判断待ち
- [x] 2回目の窓（2026-12-19）: 共有のbareリポジトリ（A案）をminerva規模で測った。clone --shared 5秒、push 3秒、同時4つも安全、可視性は計測できないほど小さい。作業ツリーをVolumeに置くのは200秒（置かない）。[結果](../spikes/volume-rwx-spike-results.md)
- [x] 結果を踏まえ、有効にする基盤の推奨（Longhorn RWX＋`nfsOptions: actimeo=0`、共有はbareリポジトリ・成果物に限る）と、容量計画（`docs/design/application-execution-design.md`の3.7、ADR-0176決定6、`volumes.md`）を文書にした。本番での有効化の判断は運用者に残る

## ローカル（Kind）でRWXを使う（2026-12-19）

- [x] `DEV_RWX_NFS=1 deploy/dev/cluster/stack.sh up`で有効になる。`rwx-nfs.yaml`（NFSサーバーPod、StorageClass `rwx-nfs-dev`、静的PV 6本）を適用し、`orchestrator`と`application-admin`に`config.volumeRWXStorageClass: rwx-nfs-dev`を渡す（両チャートに`config.volumeRWXStorageClass`を新設。空ならRWXは無効）。未設定なら上書きを消すので、RWXは拒否される。`kubectl set env`は要らない
- [x] **Kind固有の罠**: kubelet（ノード）のカーネルNFSクライアントは、同じノードのClusterIP・NodePortに届かずマウントが固まる（Cilium。別ノードのNodePortとPod IP直指定は通る）。そのためNFSサーバーは`hostNetwork`でcontrol-planeノードに置き、PVはそのノードのDockerネットワーク上のIPを指す（`stack.sh`が`__NFS_SERVER_IP__`を置き換える）。NFSサーバーは起動後90秒の猶予期間があり、その間はPodのマウントが待たされる
- [x] 確認: PVC（RWX）がBoundになり、2つのPodが同じPVを共有して書き込みと追記が互いに見える。前提はホストの`sudo modprobe nfs`と`sudo modprobe nfsd`（2回に分ける）。容量の制限と可視性の基準は測れない（普通のNFS）。PVは1回だけ使われ、Retainのまま残る（再利用するにはPVを消して再適用）
- [x] 通しの確認（2026-12-19）: `DEV_PG_TX_POOLER=1 DEV_RWX_NFS=1 stack.sh up`を最後まで流し、2つのチャートに`rwx-nfs-dev`が入ってReadyになった。CLI（`--profile kind`）で`volumes create --access-mode rwx`→PVCがBound→同じ`--task-id`のWorkspace2つ（`--volume rwx-local:/work:/shared`）が`/work`を共有し、書き込みと追記が互いに見えた。`/shared`は`ro`で書けない。Volumeは使用中に`USED_BY`へWorkspaceを示し、Workspaceと一緒に削除して後片付けできた。`kubectl set env`は不要
- [ ] 未対応: `workload`モードの別クラスタには渡していない（`up`のみ）

## 対象外

- Volumeのバックアップ・スナップショット・移動（段階1と同じく提供しない）
- 複数レプリカのApplicationがRWXを共有する使い方（ADR-0176の未決。決まってから別に起こす）
- Workspaceをまたぐファイルロックの代替（効かないことを文書にするだけ）
