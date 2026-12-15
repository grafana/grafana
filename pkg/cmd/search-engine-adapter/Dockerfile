FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
COPY --chmod=0555 search-engine-adapter /usr/local/bin/search-engine-adapter
ENTRYPOINT ["/usr/local/bin/search-engine-adapter"]
