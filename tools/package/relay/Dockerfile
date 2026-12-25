FROM scratch
COPY --chmod=0555 alva-relay /alva-relay
COPY --chmod=0444 LICENSE NOTICE LICENSE.ghostty LICENSE.uniseg LICENSE.yamux /
USER 65532:65532
EXPOSE 8443
ENTRYPOINT ["/alva-relay"]
