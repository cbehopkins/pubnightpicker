import Modal from "./Modal";
import Button from "./Button";
import styles from "./PollVote.module.css";

export default function ShowVoters(params) {
    const voterList = params.votes || [];
    const voterProfiles = params.voterProfiles || {};

    return <Modal>
        <div className={styles.show_votes}>
            <h3>Current Voters</h3>
            <table >
                <tbody>
                    {voterList.map((voter) => {
                        const profile = voterProfiles[voter];
                        const voterName = profile?.votesVisible === false
                            ? "No Name Recorded"
                            : profile?.name || "No Name Recorded";
                        return <tr key={voter}>
                            <td>{voterName}</td>
                        </tr>
                    })}
                </tbody>
            </table>
            <Button type="button" variant="secondary" onClick={params.on_cancel}>Close</Button>
        </div>
    </Modal>
}
