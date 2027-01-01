# ADR-0001: コントロールプレーンの実装言語にGoを採用

**Date**: 2026-09-04
**Status**: accepted
**Deciders**: lon9

## Context

Kubernetesをデータプレーンとして利用するPaaS基盤のコントロールプレーンを、複数サービスに分割されたマイクロサービス群として設計するにあたり、実装言語を確定させる必要があった。サービス間通信にはgRPCを採用する方針であり、Kubernetesのエコシステム（controller-runtime等）との親和性も考慮対象になる。

## Decision

コントロールプレーンの全マイクロサービス（IAM/Project/Application/Build/Release/Orchestrator等）をGoで実装する。

## Alternatives Considered

設計ドキュメント上、他言語との明示的な比較検討は記録されていない。Go採用は設計全体の前提条件として最初に確定された。

## Consequences

### Positive
- controller-runtime等のKubernetesエコシステムのGo資産をそのまま利用できる
- 単一言語での運用によりCI/CD・ツールチェーンがシンプルになる
- `pkg/authz`のような社内共有ライブラリを1言語に絞って提供できる（[ADR-0005](0005-iam-three-process-separation.md)参照）

### Negative
- 将来Go以外の言語が必要になった場合（例: 特定ドメインでの機械学習系サービス等）、都度個別に技術選定し直す必要がある

### Risks
- 固定されるのはprotoによる契約（言語非依存）であり実装言語ではない、という整理がされているため（iam-service-design.md 6章）、将来他言語のサービスを追加する際もIAM側の契約変更は不要。この設計上の分離により、Go一本化のロックイン度合いは実務上限定的
