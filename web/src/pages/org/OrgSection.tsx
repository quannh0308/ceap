import { Tabs, TabPanel, useTab } from '../../ui/Tabs';
import { MembersTab } from './Members';
import { TreeTab } from './Tree';

const ORG_TABS = [
  { id: 'tree', label: 'Tree' },
  { id: 'members', label: 'Members' },
];

export function OrgSection() {
  const [tab, setTab] = useTab(ORG_TABS);
  return (
    <>
      <Tabs label="Organization" tabs={ORG_TABS} current={tab} onSelect={setTab} />
      <TabPanel id={tab}>
        {tab === 'tree' && <TreeTab />}
        {tab === 'members' && <MembersTab />}
      </TabPanel>
    </>
  );
}
