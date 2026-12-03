# Test SSH server (used by backend/tests/tunnel). Never use this image for anything real: the password is public.
FROM alpine:latest
RUN apk add --no-cache openssh \
 && adduser -D -s /bin/sh tester && echo 'tester:tunnel-test-pw' | chpasswd \
 && mkdir -p /home/tester/.ssh && chown tester:tester /home/tester/.ssh && chmod 700 /home/tester/.ssh \
 && printf 'PasswordAuthentication yes\nPubkeyAuthentication yes\nAllowTcpForwarding yes\nUsePAM no\n' > /etc/ssh/sshd_config.d/dbview.conf # first value wins in sshd, and the Include is read before the stock AllowTcpForwarding no
COPY entrypoint.sh /entrypoint.sh
ENTRYPOINT ["/entrypoint.sh"]
