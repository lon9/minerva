# Runs in the aws-cli container on the server. The same three buckets as deploy/infra/backup-buckets/aws.sh:
# versioned and locked. GOVERNANCE, so that the drill can be cleaned up.
set -euo pipefail

AWS_ACCESS_KEY_ID=$(sed -n 's/^ACCESS_KEY_ID=//p' /config-in/admin.env)
AWS_SECRET_ACCESS_KEY=$(sed -n 's/^ACCESS_SECRET_KEY=//p' /config-in/admin.env)
export AWS_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY AWS_DEFAULT_REGION=us-east-1 AWS_PAGER=
s3() { aws --endpoint-url http://seaweedfs:8333 s3api "$@"; }

for i in $(seq 30); do
  s3 list-buckets >/dev/null 2>&1 && break
  [ "$i" -lt 30 ] || { echo "the storage does not answer" >&2; exit 1; }
  sleep 2
done

for bucket in minerva-postgres minerva-etcd minerva-replica; do
  s3 head-bucket --bucket "$bucket" >/dev/null 2>&1 ||
    s3 create-bucket --bucket "$bucket" --object-lock-enabled-for-bucket >/dev/null
  s3 put-object-lock-configuration --bucket "$bucket" --object-lock-configuration \
    '{"ObjectLockEnabled":"Enabled","Rule":{"DefaultRetention":{"Mode":"GOVERNANCE","Days":@@DAYS@@}}}'
done

# The replicator never deletes, and its key must not be able to (ADR-0137).
s3 put-bucket-policy --bucket minerva-replica --policy '{"Version":"2012-10-17","Statement":[{"Effect":"Deny","Principal":"*",
  "Action":["s3:DeleteObject","s3:DeleteObjectVersion","s3:BypassGovernanceRetention"],"Resource":"arn:aws:s3:::minerva-replica/*"}]}'
echo "buckets ready"
