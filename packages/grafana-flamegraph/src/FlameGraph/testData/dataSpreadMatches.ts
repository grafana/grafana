import { type DataFrameDTO, FieldType } from '@grafana/data';

type Node = { label: string; self: number; children?: Node[] };

const SECOND = 1e9;

const jobs = Array.from({ length: 20 }, (_, i): Node => ({
  label: `com/example/app/Job${i + 1}.run`,
  self: 100,
  children: [
    { label: 'com/example/json/JsonWriter.write', self: 30 + i },
    { label: 'java/util/HashMap.get', self: 50 },
  ],
}));

const tree: Node = {
  label: 'total',
  self: 0,
  children: [
    {
      label: 'libjvm.so/G1ConcurrentMark::mark_from_roots',
      self: 2000,
      children: [{ label: 'libjvm.so/G1ParScanThreadState::trim_queue', self: 1500 }],
    },
    {
      label: 'java/lang/Thread.run',
      self: 0,
      children: [
        {
          label: 'com/example/json/JsonMapper.readValue',
          self: 0,
          children: [
            {
              label: 'com/example/json/JsonParser.parseObject',
              self: 0,
              children: [
                {
                  label: 'com/example/app/ReportBuilder.build',
                  self: 3000,
                  children: [{ label: 'java/util/stream/ReferencePipeline.forEach', self: 1000 }],
                },
              ],
            },
          ],
        },
        { label: 'java/util/concurrent/ThreadPoolExecutor$Worker.run', self: 0, children: jobs },
      ],
    },
    {
      label: 'java/util/concurrent/ForkJoinWorkerThread.run',
      self: 0,
      children: [{ label: 'com/example/json/JsonParser.parse', self: 400 }],
    },
  ],
};

const level: number[] = [];
const value: number[] = [];
const self: number[] = [];
const label: string[] = [];

function add(node: Node, depth: number): number {
  const index = level.length;
  level.push(depth);
  value.push(0);
  self.push(node.self * SECOND);
  label.push(node.label);
  let total = node.self * SECOND;
  for (const child of node.children ?? []) {
    total += add(child, depth + 1);
  }
  value[index] = total;
  return total;
}
add(tree, 0);

export const spreadMatchesData: DataFrameDTO = {
  name: 'response',
  refId: 'A',
  fields: [
    { name: 'level', values: level },
    { name: 'value', values: value, config: { unit: 'ns' } },
    { name: 'self', values: self, config: { unit: 'ns' } },
    { name: 'label', values: label, type: FieldType.string },
  ],
};
