# Keycloak, made ready once: what it otherwise works out at each start takes a minute.
FROM quay.io/keycloak/keycloak:26.8.4@sha256:d6fa62cdbf02f731d58ecc23d26dc90d3696a7bd839d6452189ad19b454bb165
RUN /opt/keycloak/bin/kc.sh build --db=dev-file
ENTRYPOINT ["/opt/keycloak/bin/kc.sh", "start", "--optimized"]
