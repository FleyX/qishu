FROM debian:13-slim
RUN groupadd -g 17000 qishu && useradd -u 17000 -g qishu -M qishu \
 && install -d -o qishu -g qishu -m 0700 /var/lib/qishu \
 && install -d -g qishu -m 0710 /run/qishu \
 && install -d -o qishu -g qishu -m 0700 /etc/qishu \
 && printf '%s\n' '{"mode":"native","listen":"127.0.0.1:7380"}' > /etc/qishu/config.json \
 && chown qishu:qishu /etc/qishu/config.json && chmod 0600 /etc/qishu/config.json
COPY qishu fixture /usr/local/bin/
