#!/bin/bash
# Dev workspace in tmux: backend, frontend, docker logs and a free shell.
# Start or reconnect: ./dev.sh
# Stop: tmux kill-session -t kb   (then: make dev-infra-down, to stop Docker too)
cd "$(dirname "$0")" || exit 1

# Already running? Just reconnect
tmux has-session -t kb 2>/dev/null && exec tmux attach -t kb

make dev-infra || exit 1                       # start Docker services

tmux new-session -d -s kb                      # top left: backend
tmux send-keys -t kb 'make run' C-m
tmux split-window -h -t kb                     # top right: frontend
tmux send-keys -t kb 'make frontend-dev' C-m
tmux split-window -v -t kb                     # bottom right: docker logs
tmux send-keys -t kb 'docker compose -f docker-compose.dev.yml logs -f' C-m
tmux select-pane -t kb -L                      # bottom left: free shell
tmux split-window -v -t kb
tmux attach -t kb
