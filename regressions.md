# Regressions

## Webhook end-to-end cases call a removed command

`TestWebhooksOnKind` and `TestWebhookGatewayOnKind` run `octoba webhooks` to register stream subjects. The controller change removed that command and moved subject registration into the controller, which watches the `webhooks` ConfigMap. The cases should drop the command and wait for the controller to register the subjects.
