# ADR-0010: Node AgentはUnix Domain Socketでローカル公開する

**Date**: 2026-09-04
**Status**: accepted
**Deciders**: lon9

## Context

IAM Authz Node Agent（DaemonSet）が提供するgRPCインターフェースを、同一ノード上の各サービスPodからどのように呼び出させるかを決める必要があった。

## Decision

IAM Authz Node AgentはhostPathボリューム（例: `/var/run/minerva/authz.sock`）経由のUnix Domain SocketでgRPCを公開する。ソケットファイルは専用GID所有・モード`0660`で作成し、呼び出し側Podは`securityContext.supplementalGroups`にこのGIDを追加して接続する。各サービスのPod specはこのhostPathを読み取り専用でマウントし、共通のHelmチャート/Podテンプレートで標準化する。

## Alternatives Considered

### Alternative 1: hostNetwork + hostPort
- **Pros**: 標準的なTCPソケットとして扱える
- **Cons**: ノードのネットワーク名前空間を共有する必要があり、ポート衝突の懸念がある
- **Why not**: UDSであればノードのネットワーク名前空間を共有せずに済み、ポート衝突の懸念もない

## Consequences

### Positive
- ノードのネットワーク名前空間を共有せずに済み、ポート衝突が発生しない
- hostPathマウントの有無とファイルパーミッション（GID+モード）の二重の制御になり、マウントテンプレートに誤りがあっても接続をブロックできる（多層防御）

### Negative
- 各サービスのPod specに、hostPathマウントと`supplementalGroups`設定を漏れなく含める運用規律が必要になる（共通Helmチャートでの標準化に依存する）

### Risks
- 共通Helmチャート/Podテンプレートを経由しない独自Podデプロイが発生した場合、マウント漏れによりフォールバック経路（IAM Authzへの直接gRPC）に常時流れる可能性がある
