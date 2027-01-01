#!/usr/bin/env bash
# The three off-cluster backup buckets on AWS (ADR-0137) and one key for each: versioned, with object lock,
# private. Run it in AWS CloudShell of an account that holds nothing else of the installation:
#
#   ./aws.sh PREFIX REGION RETENTION_DAYS MODE       e.g. ./aws.sh acme-minerva ap-northeast-1 14 COMPLIANCE
#
# GOVERNANCE lets the account's administrator delete a locked version (a drill). COMPLIANCE lets nobody,
# not even the root user, until the days are over (production; at least 14).
#
# It writes postgres-backup.env, etcd-backup.env and backup-destination.env here (mode 0600). Move them to
# ~/.config/minerva of the workstation, then delete them. Run again, it makes no second key.
set -euo pipefail

die() { printf 'aws.sh: %s\n' "$*" >&2; exit 1; }
[ $# -eq 4 ] || { sed -n '2,/^set -euo/p' "${BASH_SOURCE[0]}" | sed '$d'; exit 2; }
prefix=$1 region=$2 days=$3 mode=$4
[[ $prefix =~ ^[a-z0-9][a-z0-9-]{1,40}$ ]] || die "PREFIX: lowercase letters, digits and hyphens"
[[ $region =~ ^[a-z]+(-[a-z]+)+-[0-9]$ ]] || die "REGION: e.g. ap-northeast-1"
[[ $days =~ ^[1-9][0-9]{0,3}$ ]] || die "RETENTION_DAYS: a number of days"
case $mode in GOVERNANCE | COMPLIANCE) ;; *) die "MODE: GOVERNANCE or COMPLIANCE" ;; esac
export AWS_DEFAULT_REGION=$region AWS_PAGER=

make_bucket() {
  local bucket=$1 location=()
  if ! aws s3api head-bucket --bucket "$bucket" >/dev/null 2>&1; then
    # us-east-1 is the one region that must not be named.
    [ "$region" = us-east-1 ] || location=(--create-bucket-configuration "LocationConstraint=$region")
    aws s3api create-bucket --bucket "$bucket" --object-lock-enabled-for-bucket ${location[@]+"${location[@]}"} >/dev/null
  fi
  aws s3api put-public-access-block --bucket "$bucket" \
    --public-access-block-configuration BlockPublicAcls=true,IgnorePublicAcls=true,BlockPublicPolicy=true,RestrictPublicBuckets=true
  aws s3api put-object-lock-configuration --bucket "$bucket" --object-lock-configuration \
    "{\"ObjectLockEnabled\":\"Enabled\",\"Rule\":{\"DefaultRetention\":{\"Mode\":\"$mode\",\"Days\":$days}}}" >/dev/null
}

# expire BUCKET [PREFIX DAYS]: a delete only hides a version, so without this the bucket grows for ever.
# What is under PREFIX goes after DAYS, though nobody deletes it.
expire() {
  local rules='{"ID":"minerva-old-versions","Status":"Enabled","Filter":{"Prefix":""},"NoncurrentVersionExpiration":{"NoncurrentDays":1},"AbortIncompleteMultipartUpload":{"DaysAfterInitiation":3}}'
  [ $# -eq 1 ] || rules+=",{\"ID\":\"minerva-expire\",\"Status\":\"Enabled\",\"Filter\":{\"Prefix\":\"$2\"},\"Expiration\":{\"Days\":$3}}"
  aws s3api put-bucket-lifecycle-configuration --bucket "$1" --lifecycle-configuration "{\"Rules\":[$rules]}" >/dev/null
}

# make_key USER BUCKET FILE ACTIONS: no key may delete a version or pass over the lock.
make_key() {
  local user=$1 bucket=$2 file=$3 actions=$4
  aws iam get-user --user-name "$user" >/dev/null 2>&1 || aws iam create-user --user-name "$user" >/dev/null
  aws iam put-user-policy --user-name "$user" --policy-name backup --policy-document "{\"Version\":\"2012-10-17\",\"Statement\":[
    {\"Effect\":\"Allow\",\"Action\":[\"s3:ListBucket\",\"s3:GetBucketLocation\",\"s3:ListBucketMultipartUploads\"],\"Resource\":\"arn:aws:s3:::$bucket\"},
    {\"Effect\":\"Allow\",\"Action\":[$actions],\"Resource\":\"arn:aws:s3:::$bucket/*\"}]}"
  if [ "$(aws iam list-access-keys --user-name "$user" --query 'length(AccessKeyMetadata)' --output text)" != 0 ]; then
    echo "$user has a key already: $file is not written" >&2
    return
  fi
  (umask 077; aws iam create-access-key --user-name "$user" --query 'AccessKey.[AccessKeyId,SecretAccessKey]' --output text |
    awk '{print "ACCESS_KEY_ID=" $1; print "ACCESS_SECRET_KEY=" $2}' >"$file")
}

write='"s3:GetObject","s3:PutObject","s3:AbortMultipartUpload","s3:ListMultipartUploadParts"'
for name in postgres etcd replica; do make_bucket "$prefix-$name"; done
expire "$prefix-postgres"
expire "$prefix-etcd"
# The replicator never deletes. Only the tenant databases' backups go: the audit archives beside them are kept
# as long as their Projects ask (ADR-0051), which no rule here knows. "platform" is the replica's clusterName.
expire "$prefix-replica" platform/sys-database-backups/ "$((days + 1))"
make_key "$prefix-postgres" "$prefix-postgres" postgres-backup.env "$write,\"s3:DeleteObject\""
make_key "$prefix-etcd" "$prefix-etcd" etcd-backup.env "$write,\"s3:DeleteObject\""
make_key "$prefix-replica" "$prefix-replica" backup-destination.env "$write"

cat <<EOF
export MINERVA_BACKUP_ENDPOINT=https://s3.$region.amazonaws.com
export MINERVA_BACKUP_REGION=$region
export MINERVA_BACKUP_BUCKET=$prefix-replica
export MINERVA_POSTGRES_BACKUP_BUCKET=$prefix-postgres
# etcd-snapshot.yaml: endpointURL and region as above, bucket $prefix-etcd
EOF
