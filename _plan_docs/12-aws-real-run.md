# Real AWS run: Session Manager tunnel and RDS IAM login

One sitting, about 40 minutes, a few cents of cost. It checks what the fake CLIs cannot: the real `aws` and plugin output (ready line, error texts) and a real RDS IAM token. Nothing here was run by the agents; no real cloud was called while building.

The test is `TestRealAWS` in `backend/tests/tunnel/real_aws_test.go`. It is skipped unless `DBVIEW_REAL_AWS=1`. It uses your machine's `aws` and your own sign-in, opens the tunnel, connects with the PostgreSQL driver and checks that Close leaves no process behind.

## 1. Prerequisites

| Need | Check |
|---|---|
| AWS CLI v2 | `aws --version` |
| Session Manager plugin | `session-manager-plugin --version` (install: https://docs.aws.amazon.com/systems-manager/latest/userguide/session-manager-working-with-install-plugin.html) |
| A profile you can sign in with | `aws sso login --profile <profile>` then `aws sts get-caller-identity --profile <profile>` |
| Permissions | create IAM roles, EC2 instances and RDS instances in a sandbox account; the same user later needs `ssm:StartSession` (on the instance and on document `AWS-StartPortForwardingSessionToRemoteHost`) and `rds-db:connect` |
| Go (Docker is not needed) | `go version` |

Pick a region and use it everywhere. The sample commands use shell variables:

```sh
export AWS_PROFILE=<profile> R=eu-west-1          # R is your region
export AWS_REGION=$R
```

## 2. Create the throwaway setup (skip if you already have an SSM-managed instance and an RDS PostgreSQL in the same VPC)

Both resources go in the default VPC and its default security group, which allows traffic between its members, so no rule edits are needed. Delete everything in section 6.

```sh
# instance role (SSM agent permission)
aws iam create-role --role-name dbview-test-ssm --assume-role-policy-document \
  '{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"ec2.amazonaws.com"},"Action":"sts:AssumeRole"}]}'
aws iam attach-role-policy --role-name dbview-test-ssm --policy-arn arn:aws:iam::aws:policy/AmazonSSMManagedInstanceCore
aws iam create-instance-profile --instance-profile-name dbview-test-ssm
aws iam add-role-to-instance-profile --instance-profile-name dbview-test-ssm --role-name dbview-test-ssm
sleep 15

# instance (Amazon Linux 2023 has the SSM agent installed)
AMI=$(aws ssm get-parameter --name /aws/service/ami-amazon-linux-latest/al2023-ami-kernel-default-x86_64 --query Parameter.Value --output text)
export INSTANCE=$(aws ec2 run-instances --image-id $AMI --instance-type t3.nano --iam-instance-profile Name=dbview-test-ssm \
  --tag-specifications 'ResourceType=instance,Tags=[{Key=Name,Value=dbview-test}]' --query 'Instances[0].InstanceId' --output text)
echo $INSTANCE

# database (IAM login on; the master password stays in this shell only)
export MASTERPW=$(openssl rand -base64 18 | tr -d '/+=@ ')
aws rds create-db-instance --db-instance-identifier dbview-test --engine postgres --db-instance-class db.t4g.micro \
  --allocated-storage 20 --master-username dbadmin --master-user-password "$MASTERPW" \
  --enable-iam-database-authentication --no-publicly-accessible --no-multi-az --backup-retention-period 0
aws rds wait db-instance-available --db-instance-identifier dbview-test        # about 5 to 10 minutes
export DBHOST=$(aws rds describe-db-instances --db-instance-identifier dbview-test --query 'DBInstances[0].Endpoint.Address' --output text)
export DBRES=$(aws rds describe-db-instances --db-instance-identifier dbview-test --query 'DBInstances[0].DbiResourceId' --output text)
```

Wait until the instance shows as managed (a few minutes after launch):

```sh
aws ssm describe-instance-information --filters Key=InstanceIds,Values=$INSTANCE --query 'InstanceInformationList[0].PingStatus' --output text
```

Expected: `Online`. If it prints `None`, wait and retry; if it never comes, check the role is attached (`aws ec2 describe-instances ... IamInstanceProfile`).

## 3. Run 1: tunnel with the master password

```sh
cd backend
DBVIEW_REAL_AWS=1 REAL_AWS_PROFILE=$AWS_PROFILE REAL_AWS_REGION=$R REAL_AWS_INSTANCE=$INSTANCE \
REAL_AWS_DB_HOST=$DBHOST REAL_AWS_DB_USER=dbadmin REAL_AWS_DB_PASSWORD="$MASTERPW" \
go test -count=1 -v -run TestRealAWS ./tests/tunnel
```

Expected (times will differ):

```
step resolve CLI    ok=true  ...  aws, session-manager-plugin
step authenticate   ok=true
step open tunnel    ok=true
step reach target   ok=true
connected through the tunnel: PostgreSQL 1x.x
tunnel log:
Starting session with SessionId: <your-user>-0123456789abcdef
Port 5xxxx opened for sessionId <...>.
Waiting for connections...
--- PASS: TestRealAWS
```

What to look at: the `open tunnel` step must take a few seconds, not 30 (a 30 s step then a TIMEOUT means the ready line differs; copy the real tunnel log from the error detail into `tunnel/aws.go`, the `ready` pattern). `reach target` ok means the instance reached the database host and port.

## 4. Run 2: IAM database login

Create the IAM database user once. Open a manual tunnel in a second terminal (this is the same command DBView runs):

```sh
aws ssm start-session --target $INSTANCE --document-name AWS-StartPortForwardingSessionToRemoteHost \
  --parameters "{\"host\":[\"$DBHOST\"],\"portNumber\":[\"5432\"],\"localPortNumber\":[\"15432\"]}"
```

Then, in the first terminal (needs `psql`; or run the two statements with any client against `127.0.0.1:15432`):

```sh
PGPASSWORD="$MASTERPW" PGSSLMODE=require psql -h 127.0.0.1 -p 15432 -U dbadmin postgres \
  -c "CREATE USER iamuser;" -c "GRANT rds_iam TO iamuser;"
```

Stop the manual tunnel (Ctrl+C). Allow your identity to log in (skip if it is an administrator):

```sh
ACCOUNT=$(aws sts get-caller-identity --query Account --output text)
# attach this statement to the policy of the identity you use:
#   {"Effect":"Allow","Action":"rds-db:connect","Resource":"arn:aws:rds-db:'$R':'$ACCOUNT':dbuser:'$DBRES'/iamuser"}
```

Run:

```sh
DBVIEW_REAL_AWS=1 REAL_AWS_IAM=1 REAL_AWS_PROFILE=$AWS_PROFILE REAL_AWS_REGION=$R REAL_AWS_INSTANCE=$INSTANCE \
REAL_AWS_DB_HOST=$DBHOST REAL_AWS_DB_USER=iamuser \
go test -count=1 -v -run TestRealAWS ./tests/tunnel
```

Expected: the same lines as run 1 with one more first line, `step get database token ok=true`, and `--- PASS`. The token is never printed.

## 5. Error messages to confirm with the real tools

Each should give a short message and a hint, not a stack of AWS text. Run the same test after each change and write down what you see (the patterns are one table in `backend/tunnel/errors.go`).

| Do | Expect |
|---|---|
| `aws sso logout --profile $AWS_PROFILE` (SSO profiles) | `TUNNEL_FAILED: Your AWS sign-in has expired.` with hint `Run aws sso login --profile <profile>` |
| `REAL_AWS_REGION=us-east-2` (a region without the instance) | an error at `open tunnel` or `authenticate`; ideally "could not be reached in that region" or "not connected"; note the real text if it falls to the generic "AWS could not set this up." |
| `REAL_AWS_INSTANCE=i-00000000000000000` | `The instance is not connected to Session Manager.` or the generic message with the real AWS text in the detail |
| rename the plugin binary for a minute (`mv $(which session-manager-plugin) /tmp/smp`, move it back after) | `The AWS Session Manager plugin is missing.` |
| the instance stopped (`aws ec2 stop-instances ...`) | `open tunnel` fails or times out with a TargetNotConnected text |

If any real text does not match a rule, add one line to `rules` in `backend/tunnel/errors.go` and a case to `TestHelpfulErrors` with a fake mode.

## 6. Cleanup (in this order)

```sh
aws rds delete-db-instance --db-instance-identifier dbview-test --skip-final-snapshot --delete-automated-backups
aws ec2 terminate-instances --instance-ids $INSTANCE
aws iam remove-role-from-instance-profile --instance-profile-name dbview-test-ssm --role-name dbview-test-ssm
aws iam delete-instance-profile --instance-profile-name dbview-test-ssm
aws iam detach-role-policy --role-name dbview-test-ssm --policy-arn arn:aws:iam::aws:policy/AmazonSSMManagedInstanceCore
aws iam delete-role --role-name dbview-test-ssm
unset MASTERPW
```

Check nothing is left: `aws rds describe-db-instances --query 'DBInstances[].DBInstanceIdentifier'` and `aws ec2 describe-instances --filters Name=tag:Name,Values=dbview-test --query 'Reservations[].Instances[].State.Name'` (terminated is fine). Remove any `rds-db:connect` statement you added. The test leaves nothing on disk.

## 7. After the run

Record the date and result in `_plan_docs/03-parity-check-plan.md`'s manual runs, and if a ready line or error text differed, fix the provider file and note it in `_architecture_docs/07-tunnel-architecture.md`.
