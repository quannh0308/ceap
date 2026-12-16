import { Tabs, TabPanel, useTab } from '../../ui/Tabs';
import { LimitsTab } from './Limits';
import { MembersTab } from './Members';
import { OwnershipTab } from './Ownership';
import { SharingTab } from './Sharing';
import { TreeTab } from './Tree';

const ORG_TABS = [
  { id: 'tree', label: 'Tree' },
  { id: 'members', label: 'Members' },
  { id: 'limits', label: 'Limits' },
  { id: 'ownership', label: 'Ownership' },
  { id: 'sharing', label: 'Sharing' },
];

export function OrgSection() {
  const [tab, setTab] = useTab(ORG_TABS);
  return (
    <>
      <Tabs label="Organization" tabs={ORG_TABS} current={tab} onSelect={setTab} />
      <TabPanel id={tab}>
        {tab === 'tree' && <TreeTab />}
        {tab === 'members' && <MembersTab />}
        {tab === 'limits' && <LimitsTab />}
        {tab === 'ownership' && <OwnershipTab />}
        {tab === 'sharing' && <SharingTab />}
      </TabPanel>
    </>
  );
}
