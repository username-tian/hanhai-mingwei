@echo off
REM 瀚海明微 一键启动（Windows 重启后运行本文件即可）
REM 要求：WSL2 + Ubuntu-22.04 + docker-ce 已安装（本机已完成）

echo [1/2] 启动 WSL 内的 Docker 守护进程（含 ES 所需内核参数）...
wsl -d Ubuntu-22.04 -u root -- bash -c "sysctl -w vm.max_map_count=262144; nohup dockerd --registry-mirror=https://dockerproxy.net --registry-mirror=https://docker.1ms.run >/var/log/dockerd.log 2>&1 & sleep 8; docker ps >/dev/null 2>&1 && echo docker daemon OK || tail -5 /var/log/dockerd.log"

echo [2/2] 容器将随 docker 自动拉起（restart: unless-stopped），等待 15 秒后查看状态...
timeout /t 15 /nobreak >nul
wsl -d Ubuntu-22.04 -u root -- bash -c "cd /mnt/e/ragflow/docker && docker compose ps --format 'table {{.Name}}\t{{.Status}}'"

echo.
echo 就绪后访问：Web http://localhost/    API http://localhost:9380
pause
