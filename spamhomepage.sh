#!/bin/bash
echo "Spamming homepage to generate logs and trigger rotation..."
for i in {1..5000}; do
  curl -s http://localhost:8899/ > /dev/null &
  if (( i % 100 == 0 )); then
    wait
  fi
done
wait
echo "Spamming complete."
