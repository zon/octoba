Install the controller resources in the Helm chart

The chart now creates the controller Deployment, ServiceAccount, ClusterRole, and RoleBindings. The Deployment runs `octoba controller` with the chart image, one replica, the `Recreate` strategy, the connection and limits in its environment, and the source NATS Secret mounted at `/etc/octoba/nats`.

The controller ClusterRole grants access to `OctobaConfig` resources and status, WorkflowTemplates, Workflows, ConfigMaps, Secrets, and Leases. Each repository namespace gets a controller RoleBinding in addition to the workflow binding.

Added chart render tests for the controller Deployment, ServiceAccount, ClusterRole permissions, release RoleBinding, and per-repository RoleBindings, including duplicate repository namespaces.

octoba-config-controller-Bhwtfvd
