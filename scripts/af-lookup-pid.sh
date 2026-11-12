#!/bin/bash
# Resolve phase name → AnandFactory program ID
# Usage: af-lookup-pid.sh <phase>
case "$1" in
  provision) echo "f7dc6a58-d754-4699-9890-207fd65735f5" ;;
  fct)       echo "8b2b4615-a514-49a0-9913-8035af1ce623" ;;
  rf)        echo "e096e63c-ee86-421d-a8f1-7894396ac479" ;;
  acoustic)  echo "0ca194b4-1d47-411f-a5ca-4354df503cb4" ;;
  slt)       echo "63e1d035-55a8-4f94-b9f7-5a2b85c6450c" ;;
  system)        echo "e0da1973-c3e2-412f-8d00-8c5d3223d0d9" ;;
  flash-golden)  echo "c5d1347c-f0b6-45db-aa51-3073c2a6b82e" ;;
  mfg)           echo "2dfa1489-56c3-4b68-a0d1-a3874287bac5" ;;
  *)             echo "" ;;
esac
