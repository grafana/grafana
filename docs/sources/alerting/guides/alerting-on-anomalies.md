---
canonical: https://grafana.com/docs/grafana/latest/alerting/guides/alerting-on-anomalies/
description: Learn how to alert on anomalies in Grafana Alerting by detecting series that differ from their group or from their historical pattern, using PromQL queries or Grafana Machine Learning.
keywords:
  - grafana
  - alerting
  - guide
  - anomalies
  - outliers
products:
  - cloud
  - enterprise
  - oss
title: Alerting on anomalies
menuTitle: Alerting on anomalies
weight: 1051
---

# Alerting on anomalies

An anomaly is a value that doesn't match the expected behavior of a signal. For example, one Pod uses much more CPU than its replicas, or traffic is far above the same time last week.

A standard alert rule compares a signal with a fixed threshold. A fixed threshold doesn't work when the normal level of a signal changes over time, or when it differs between members of a group. An anomaly alert compares the signal with an expected value instead, and fires when the signal is far from it.

Every anomaly alert has three parts:

- **Expected value:** What the signal should be. It comes from the other members of a group, or from the signal's own history.
- **Deviation measure:** How far the real value is from the expected value, such as "more than twice the expected value" or "more than two standard deviations above it".
- **Threshold:** How far is too far. A lower threshold detects smaller deviations and creates more alerts.

This guide covers two use cases, with PromQL queries and Grafana Machine Learning:

| Use case                                     | Example                                       | PromQL                                                    | Grafana Machine Learning               |
| :------------------------------------------- | :-------------------------------------------- | :-------------------------------------------------------- | :------------------------------------- |
| A series differs from its group              | One Pod uses much more CPU than its replicas. | Compare with the group median or average.                 | Outlier detection.                     |
| A series differs from its historical pattern | Traffic is far above the same time last week. | Compare with the same time earlier or the recent average. | Forecasts and the `:anomalous` metric. |

## Alert on a series that differs from its group

Outlier detection compares each series with the rest of its group and flags the ones that deviate. For example, you can detect the one Pod in a deployment that uses much more CPU than the others.

This works best when the group has at least three members that behave alike, such as replicas, nodes, or shards. If the members of the group behave differently, filter the query to a group that behaves alike.

### Detect outliers with PromQL

The normal level of a group is its median. A member is an outlier when it's far from the median.

{{< figure src="/media/docs/alerting/screenshot-anomaly-detection-panels-promql.png" caption="An example of detecting outliers in the CPU usage of Pods." >}}

To detect outliers, you can compare each member with the median of the group and return the ones above a multiple of it:

```promql
<GROUP_QUERY> > 2 * scalar(quantile(0.5, <GROUP_QUERY>))
```

`<GROUP_QUERY>` is a query that returns one series for each member of the group. For example, the following query detects Pods that use more than twice the median CPU of all Pods:

```promql
sum by (pod) (rate(container_cpu_usage_seconds_total[5m]))
>
2 * scalar(quantile(0.5, sum by (pod) (rate(container_cpu_usage_seconds_total[5m]))))
```

The query works as follows:

1. The group query returns the CPU rate for each Pod, so there's one series for each member.
1. `quantile(0.5, ...)` calculates the median of all members.
1. `scalar(...)` turns the median into a single number, so you can compare every member with it.
1. `2 *` is the threshold. The query returns only members above twice the median.
1. Each member returned by the query creates an alert instance, so the alert tells you which Pod is the outlier.

This example detects Pods that use more than twice the median CPU of the group. Your signal and group can behave differently, so you can adjust the example to fit them:

- **Deviation measure:** The example compares each member with the median of the group. Another option is the z-score, which counts how many standard deviations a member is from the average of the group:

  ```promql
  (<GROUP_QUERY> - scalar(avg(<GROUP_QUERY>))) / scalar(stddev(<GROUP_QUERY>)) > 2
  ```

  The query works as follows:

  1. `<GROUP_QUERY> - scalar(avg(<GROUP_QUERY>))` calculates how far each member is from the average of the group.
  1. `/ scalar(stddev(<GROUP_QUERY>))` divides that distance by the standard deviation, which is the usual distance of members from the average. The result is the score of each member.
  1. `> 2` is the threshold. The query returns only members with a score above 2.

  A single outlier can't score above the square root of the number of members minus one. With five members, the highest possible score is 2, so this query never fires. Use a z-score for groups of ten or more members. At ten members, the highest possible score is 3, so a threshold of 2 detects only strong outliers. For smaller groups, use the median.

- **Sensitivity:** The multiplier sets how far from the median counts as an outlier. A lower value detects smaller deviations, and a higher value detects only extreme ones.
- **Idle signals:** A ratio can flag tiny differences when the signal is close to zero. Add a minimum value to the condition, for example `and <GROUP_QUERY> > 0.1`.
- **Group size and mixed groups:** Use at least three members. Filter the query by namespace or workload so all members behave alike. Don't mix a group of busy nodes with a group of idle nodes.
- **Pending period and late data:** Use a [pending period](/docs/grafana/<GRAFANA_VERSION>/alerting/fundamentals/alert-rule-evaluation/#pending-period) of 10 to 15 minutes, so a single odd reading doesn't send a notification. If your data arrives late, add `offset 2m` to the series selector, such as `rate(container_cpu_usage_seconds_total[5m] offset 2m)`, so the query evaluates slightly in the past.

### Detect outliers with Grafana Machine Learning

{{< admonition type="note" >}}

Grafana Machine Learning is available only in Grafana Cloud.

{{< /admonition >}}

An [outlier detector](/docs/grafana-cloud/ai-tools/machine-learning/outlier-detection/) in Grafana Machine Learning does the same job without you writing the comparison. You define a query that returns the group, and the detector flags the series that behave differently from the rest.

{{< figure src="/media/docs/grafana-cloud/machine-learning/screenshot-outlier-detector-summary.png" alt="Grafana Machine Learning: an outlier detector example." >}}

When you create a detector:

1. Define a query that returns at least three series, one for each member of the group.
1. [Choose the detection algorithm](/docs/grafana-cloud/ai-tools/machine-learning/outlier-detection/#choose-the-detection-algorithm). **DBSCAN** for series that share similar trends and **MAD** (median absolute deviation) for series that remain within a stable range.
1. Choose the sensitivity: **Low**, **Medium**, or **High**. Raise it if outliers are missed, and lower it if too many series are flagged.

Each detector creates the metric `<OUTLIER_DETECTOR_METRIC_NAME>:outliers` in the `grafanacloud-ml-metrics` data source. The metric returns `1` for a series that is an outlier and `0` for a series that behaves normally.

To alert on outliers, create an alert rule that queries the `grafanacloud-ml-metrics` data source:

```promql
<OUTLIER_DETECTOR_METRIC_NAME>:outliers
```

For the full details, refer to [View, query, and alert on outliers](/docs/grafana-cloud/ai-tools/machine-learning/outlier-detection/query-and-alerting/).

## Alert on a series that differs from its historical pattern

Many signals follow a rhythm. Traffic is higher during business hours and lower at night, and weekdays differ from weekends. For these signals, the expected value is the same time earlier, such as yesterday or last week.

### Detect anomalies with PromQL

To compare the current value with the same time one week ago, add the `offset` modifier to the series selector. The modifier reads the same data from an earlier time.

For example, the following query detects when the request rate is more than twice the rate at the same time last week:

```promql
sum(rate(http_requests_total[5m]))
>
2 * sum(rate(http_requests_total[5m] offset 1w))
```

The query works as follows:

1. The first line calculates the current request rate.
1. `offset 1w` in the second line returns the same series as it was one week ago. Because it uses the same time of day and the same weekday, it follows the weekly rhythm of the signal.
1. `2 *` is the threshold. The query returns a result only when the current value is above twice the value one week ago.

In this case, you can also adjust the query to fit your signal:

- **Offset:** Choose the offset based on the rhythm of the signal. For example, use `1d` if the signal repeats every day or `1w` if weekdays differ from weekends.
- **Sensitivity:** The multiplier sets how far from the earlier value counts as an anomaly. Raise it if the alert is noisy, and lower it if anomalies are missed. To detect unusually low values, use `<` with a value below `1`, such as `< 0.5 *`.
- **Pending period and late data:** Use a pending period of 10 to 15 minutes, as for group outliers. If your data arrives late, add the same short offset to each series selector in the query, such as `offset 2m` for the current value and `offset 1w2m` for the value one week ago.
- **Deviation measure:** The example compares the value with the same time one week ago. If the signal has no daily or weekly pattern, compare the current value with the recent past instead of a specific earlier time. A z-score can measure how many standard deviations the current value is from the average of the last period:

  ```promql
  (<QUERY> - avg_over_time((<QUERY>)[1h:5m]))
  /
  stddev_over_time((<QUERY>)[1h:5m]) > 3
  ```

  {{< figure src="/media/docs/alerting/screenshot-anomaly-detection-panels-zscore.png" caption="An example of detecting anomalies with a z-score." >}}

  The query works as follows:

  1. `<QUERY> - avg_over_time(...)` calculates how far the current value is from the average of the last hour. `[1h:5m]` is a subquery that returns the last hour of the signal, one value every five minutes.
  1. `/ stddev_over_time(...)` divides that distance by the standard deviation, which is the usual spread of the signal. The result is the score.
  1. `> 3` is the threshold. The query returns the series only when the score is above 3.

  The query needs about one hour of data before the scores are reliable. A large spike in the last hour increases the standard deviation and can hide later anomalies.

  On a flat signal, the standard deviation is close to zero, so a tiny change produces a huge score. To avoid this, add a small value, in the units of your signal, to the standard deviation in the second line of the query, such as `(stddev_over_time((<QUERY>)[1h:5m]) + 0.01) > 3`.

### Detect anomalies with Grafana Machine Learning

{{< admonition type="note" >}}

Grafana Machine Learning is available only in Grafana Cloud.

{{< /admonition >}}

A [Machine Learning forecast](/docs/grafana-cloud/ai-tools/machine-learning/forecasting/) learns patterns from a signal's history, including trends and daily or weekly seasonality. It predicts the expected value of the signal and provides a prediction interval.

{{< figure src="/media/docs/alerting/forecast-deviation-alert-v3.svg" alt="The actual value falls outside the forecast's prediction interval." >}}

An alert can fire when the actual value falls outside the prediction interval. Use the following query to detect anomalies in either direction.

```promql
<FORECAST_METRIC_NAME>:anomalous != 0
```

Each forecast creates the metric `<FORECAST_METRIC_NAME>:anomalous`, which returns `1` when the actual value is above the prediction interval, `-1` when it's below, and `0` when it's within the interval.

For more details, refer to [Alert when the actual state is outside the forecast](/docs/grafana/<GRAFANA_VERSION>/alerting/guides/alerting-on-forecasts/#alert-when-the-actual-state-is-outside-the-forecast).

## Learn more

For more information about detecting anomalies and outliers, refer to:

- [Detect outliers in a group](/docs/grafana-cloud/ai-tools/machine-learning/outlier-detection/)
- [View, query, and alert on outliers](/docs/grafana-cloud/ai-tools/machine-learning/outlier-detection/query-and-alerting/)
- [Detect anomalies outside the forecast](/docs/grafana-cloud/ai-tools/machine-learning/forecasting/detect-anomalies/)
- [Alerting on forecasts](/docs/grafana/<GRAFANA_VERSION>/alerting/guides/alerting-on-forecasts/)
- [How to use Prometheus to efficiently detect anomalies at scale](https://grafana.com/blog/how-to-use-prometheus-to-efficiently-detect-anomalies-at-scale/)
