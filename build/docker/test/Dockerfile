# Test servers for scripts/test.sh and scripts/gui-smoke.sh: beanstalkd, and an
# SSH server used as a jump host (the same image runs either one).
FROM alpine:3.24.4
RUN apk add --no-cache beanstalkd openssh-server \
 && ssh-keygen -A \
 && adduser -D -s /bin/sh jump \
 && echo 'jump:jump-password' | chpasswd \
 && install -d -o jump -g jump -m 700 /home/jump/.ssh \
 && { printf '%s\n' 'PasswordAuthentication yes' 'AllowTcpForwarding yes' 'PermitRootLogin no' \
        'MaxStartups 100' 'PerSourcePenalties no'; \
      grep -v -e '^AllowTcpForwarding' -e '^PasswordAuthentication' /etc/ssh/sshd_config; } > /tmp/c \
 && mv /tmp/c /etc/ssh/sshd_config
