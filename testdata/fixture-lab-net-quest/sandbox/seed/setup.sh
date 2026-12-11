case "$(hostname)" in
box) ip route replace 10.77.1.0/24 via 10.77.0.12 ;;
server) ip route replace 10.77.0.0/24 via 10.77.1.12 ;;
esac
