# Command Design

## `octoba apply`

Loops through every `.octoba/*.yaml` config file and:

* Looks for existing resources labels matching:
  * `app.kubernetes.io/managed-by: Octoba`
  * `app.kubernetes.io/part-of: <repo>`
  * `app.kubernetes.io/instance: <config>`
* Generates updated Kubernetes resources from the config file
* Deletes any existing resources not in the updated set
* Applies the updated resource set

`<config>` is the config file name minus it's extension. `<repo>` is the base name of the Git repo origin.

Common resources are generated before the loop using a similar process. They use use `app.kubernetes.io/component: common` instead of `app.kubernetes.io/instance`.
